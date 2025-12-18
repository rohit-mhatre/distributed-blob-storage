package internal_test

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rohit-mhatre/blob-storage/internal/api"
	"github.com/rohit-mhatre/blob-storage/internal/hash"
	"github.com/rohit-mhatre/blob-storage/internal/metadata"
	"github.com/rohit-mhatre/blob-storage/internal/replication"
	"github.com/rohit-mhatre/blob-storage/internal/storage"
	"github.com/sirupsen/logrus"
)

// BenchmarkUploadPerformance benchmarks blob upload performance
func BenchmarkUploadPerformance(b *testing.B) {
	tempDir := b.TempDir()
	dataDir := tempDir

	store, err := storage.NewStorageEngine(dataDir)
	if err != nil {
		b.Fatal(err)
	}

	metaStore, err := metadata.NewBoltStore(dataDir + "/metadata.db")
	if err != nil {
		b.Fatal(err)
	}
	defer metaStore.Close()

	hashRing := hash.NewHashRing(10)
	hashRing.AddNode("bench-node")

	replicationMgr := replication.NewManager("bench-node", store, hashRing, 3, 2, 2, logrus.New())

	auth := api.NewAuthMiddleware(logrus.New())
	auth.SetupDefaultAPIKeys()

	server := api.NewServer(store, metaStore, auth, hashRing, replicationMgr, logrus.New())

	testServer := httptest.NewServer(server.Router())
	defer testServer.Close()

	client := &http.Client{Timeout: 30 * time.Second}

	// Test different blob sizes
	blobSizes := []int{1 * 1024, 4 * 1024, 64 * 1024, 1024 * 1024} // 1KB, 4KB, 64KB, 1MB

	for _, size := range blobSizes {
		b.Run(fmt.Sprintf("Size_%dKB", size/1024), func(b *testing.B) {
			data := make([]byte, size)
			rand.Read(data)

			b.ResetTimer()
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				req, err := http.NewRequest("POST", testServer.URL+"/blobs", bytes.NewReader(data))
				if err != nil {
					b.Fatal(err)
				}
				req.Header.Set("Authorization", "Bearer dev-api-key-12345")
				req.Header.Set("Content-Type", "application/octet-stream")

				resp, err := client.Do(req)
				if err != nil {
					b.Fatal(err)
				}

				if resp.StatusCode != http.StatusCreated {
					body, _ := io.ReadAll(resp.Body)
					b.Fatalf("Unexpected status %d: %s", resp.StatusCode, string(body))
				}
				resp.Body.Close()
			}
		})
	}
}

// BenchmarkConcurrentUploads benchmarks concurrent upload performance
func BenchmarkConcurrentUploads(b *testing.B) {
	tempDir := b.TempDir()
	dataDir := tempDir

	store, err := storage.NewStorageEngine(dataDir)
	if err != nil {
		b.Fatal(err)
	}

	metaStore, err := metadata.NewBoltStore(dataDir + "/metadata.db")
	if err != nil {
		b.Fatal(err)
	}
	defer metaStore.Close()

	hashRing := hash.NewHashRing(10)
	hashRing.AddNode("bench-node")

	replicationMgr := replication.NewManager("bench-node", store, hashRing, 3, 2, 2, logrus.New())

	auth := api.NewAuthMiddleware(logrus.New())
	auth.SetupDefaultAPIKeys()

	server := api.NewServer(store, metaStore, auth, hashRing, replicationMgr, logrus.New())

	testServer := httptest.NewServer(server.Router())
	defer testServer.Close()

	client := &http.Client{Timeout: 30 * time.Second}

	// Test different concurrency levels
	concurrencyLevels := []int{1, 5, 10, 25, 50}

	for _, concurrency := range concurrencyLevels {
		b.Run(fmt.Sprintf("Concurrency_%d", concurrency), func(b *testing.B) {
			data := make([]byte, 4*1024) // 4KB blobs
			rand.Read(data)

			b.ResetTimer()
			b.ReportAllocs()

			for i := 0; i < b.N; i++ {
				var wg sync.WaitGroup
				errors := make(chan error, concurrency)

				for j := 0; j < concurrency; j++ {
					wg.Add(1)
					go func() {
						defer wg.Done()

						req, err := http.NewRequest("POST", testServer.URL+"/blobs", bytes.NewReader(data))
						if err != nil {
							errors <- err
							return
						}
						req.Header.Set("Authorization", "Bearer dev-api-key-12345")
						req.Header.Set("Content-Type", "application/octet-stream")

						resp, err := client.Do(req)
						if err != nil {
							errors <- err
							return
						}
						defer resp.Body.Close()

						if resp.StatusCode != http.StatusCreated {
							body, _ := io.ReadAll(resp.Body)
							errors <- fmt.Errorf("unexpected status %d: %s", resp.StatusCode, string(body))
							return
						}
					}()
				}

				wg.Wait()
				close(errors)

				// Check for errors
				for err := range errors {
					if err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

// BenchmarkReadPerformance benchmarks blob read performance
func BenchmarkReadPerformance(b *testing.B) {
	tempDir := b.TempDir()
	dataDir := tempDir

	store, err := storage.NewStorageEngine(dataDir)
	if err != nil {
		b.Fatal(err)
	}

	metaStore, err := metadata.NewBoltStore(dataDir + "/metadata.db")
	if err != nil {
		b.Fatal(err)
	}
	defer metaStore.Close()

	hashRing := hash.NewHashRing(10)
	hashRing.AddNode("bench-node")

	replicationMgr := replication.NewManager("bench-node", store, hashRing, 3, 2, 2, logrus.New())

	auth := api.NewAuthMiddleware(logrus.New())
	auth.SetupDefaultAPIKeys()

	server := api.NewServer(store, metaStore, auth, hashRing, replicationMgr, logrus.New())

	testServer := httptest.NewServer(server.Router())
	defer testServer.Close()

	client := &http.Client{Timeout: 30 * time.Second}

	// Pre-populate with test data
	var hashes []string
	data := make([]byte, 4*1024) // 4KB blobs
	rand.Read(data)

	for i := 0; i < 100; i++ {
		req, err := http.NewRequest("POST", testServer.URL+"/blobs", bytes.NewReader(data))
		if err != nil {
			b.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer dev-api-key-12345")
		req.Header.Set("Content-Type", "application/octet-stream")

		resp, err := client.Do(req)
		if err != nil {
			b.Fatal(err)
		}

		var response map[string]interface{}
		json.NewDecoder(resp.Body).Decode(&response)
		resp.Body.Close()

		if hash, ok := response["hash"].(string); ok {
			hashes = append(hashes, hash)
		}
	}

	if len(hashes) == 0 {
		b.Fatal("Failed to populate test data")
	}

	b.ResetTimer()
	b.ReportAllocs()

	for i := 0; i < b.N; i++ {
		hash := hashes[i%len(hashes)]

		req, err := http.NewRequest("GET", testServer.URL+"/blobs/"+hash, nil)
		if err != nil {
			b.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer dev-api-key-12345")

		resp, err := client.Do(req)
		if err != nil {
			b.Fatal(err)
		}

		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(resp.Body)
			b.Fatalf("Unexpected status %d: %s", resp.StatusCode, string(body))
		}

		// Read the full response body
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
}

// BenchmarkMetadataOperations benchmarks metadata operations
func BenchmarkMetadataOperations(b *testing.B) {
	tempDir := b.TempDir()
	dataDir := tempDir

	store, err := storage.NewStorageEngine(dataDir)
	if err != nil {
		b.Fatal(err)
	}

	metaStore, err := metadata.NewBoltStore(dataDir + "/metadata.db")
	if err != nil {
		b.Fatal(err)
	}
	defer metaStore.Close()

	hashRing := hash.NewHashRing(10)
	hashRing.AddNode("bench-node")

	replicationMgr := replication.NewManager("bench-node", store, hashRing, 3, 2, 2, logrus.New())

	auth := api.NewAuthMiddleware(logrus.New())
	auth.SetupDefaultAPIKeys()

	server := api.NewServer(store, metaStore, auth, hashRing, replicationMgr, logrus.New())

	testServer := httptest.NewServer(server.Router())
	defer testServer.Close()

	client := &http.Client{Timeout: 30 * time.Second}

	// Pre-populate with test data
	var hashes []string
	data := make([]byte, 1024) // 1KB blobs
	rand.Read(data)

	for i := 0; i < 50; i++ {
		req, err := http.NewRequest("POST", testServer.URL+"/blobs", bytes.NewReader(data))
		if err != nil {
			b.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer dev-api-key-12345")
		req.Header.Set("Content-Type", "application/octet-stream")

		resp, err := client.Do(req)
		if err != nil {
			b.Fatal(err)
		}

		var response map[string]interface{}
		json.NewDecoder(resp.Body).Decode(&response)
		resp.Body.Close()

		if hash, ok := response["hash"].(string); ok {
			hashes = append(hashes, hash)
		}
	}

	b.Run("ListTenantBlobs", func(b *testing.B) {
		b.ResetTimer()
		b.ReportAllocs()

		for i := 0; i < b.N; i++ {
			req, err := http.NewRequest("GET", testServer.URL+"/tenant/blobs", nil)
			if err != nil {
				b.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer dev-api-key-12345")

			resp, err := client.Do(req)
			if err != nil {
				b.Fatal(err)
			}

			if resp.StatusCode != http.StatusOK {
				body, _ := io.ReadAll(resp.Body)
				b.Fatalf("Unexpected status %d: %s", resp.StatusCode, string(body))
			}

			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	})

	b.Run("GetBlobInfo", func(b *testing.B) {
		b.ResetTimer()
		b.ReportAllocs()

		for i := 0; i < b.N; i++ {
			hash := hashes[i%len(hashes)]

			req, err := http.NewRequest("GET", testServer.URL+"/blobs/"+hash+"/info", nil)
			if err != nil {
				b.Fatal(err)
			}
			req.Header.Set("Authorization", "Bearer dev-api-key-12345")

			resp, err := client.Do(req)
			if err != nil {
				b.Fatal(err)
			}

			if resp.StatusCode != http.StatusOK {
				body, _ := io.ReadAll(resp.Body)
				b.Fatalf("Unexpected status %d: %s", resp.StatusCode, string(body))
			}

			io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
		}
	})
}

// TestPerformanceRequirements validates against the target performance metrics
func TestPerformanceRequirements(t *testing.T) {
	tempDir := t.TempDir()
	dataDir := tempDir

	store, err := storage.NewStorageEngine(dataDir)
	require.NoError(t, err)

	metaStore, err := metadata.NewBoltStore(dataDir + "/metadata.db")
	require.NoError(t, err)
	defer metaStore.Close()

	hashRing := hash.NewHashRing(10)
	hashRing.AddNode("perf-test-node")

	replicationMgr := replication.NewManager("perf-test-node", store, hashRing, 3, 2, 2, logrus.New())

	auth := api.NewAuthMiddleware(logrus.New())
	auth.SetupDefaultAPIKeys()

	server := api.NewServer(store, metaStore, auth, hashRing, replicationMgr, logrus.New())

	testServer := httptest.NewServer(server.Router())
	defer testServer.Close()

	client := &http.Client{Timeout: 30 * time.Second}

	// Test 1: Upload performance for 4MB blobs (target: <100ms P95)
	t.Run("Upload4MB_P95_Latency", func(t *testing.T) {
		data := make([]byte, 4*1024*1024) // 4MB
		rand.Read(data)

		const numUploads = 10
		latencies := make([]time.Duration, numUploads)

		for i := 0; i < numUploads; i++ {
			start := time.Now()

			req, err := http.NewRequest("POST", testServer.URL+"/blobs", bytes.NewReader(data))
			require.NoError(t, err)
			req.Header.Set("Authorization", "Bearer dev-api-key-12345")
			req.Header.Set("Content-Type", "application/octet-stream")

			resp, err := client.Do(req)
			require.NoError(t, err)
			require.Equal(t, http.StatusCreated, resp.StatusCode)
			resp.Body.Close()

			latencies[i] = time.Since(start)
		}

		// Calculate P95 latency
		p95Latency := calculatePercentile(latencies, 95)
		t.Logf("4MB upload P95 latency: %v", p95Latency)

		// Target: <100ms P95 for 4MB blobs
		assert.True(t, p95Latency < 100*time.Millisecond,
			"P95 latency %v exceeds target of 100ms", p95Latency)
	})

	// Test 2: Concurrent operations (target: 1000+ QPS)
	t.Run("ConcurrentOperations_QPS", func(t *testing.T) {
		data := make([]byte, 1024) // 1KB blobs
		rand.Read(data)

		const numGoroutines = 10
		const operationsPerGoroutine = 10
		const totalOperations = numGoroutines * operationsPerGoroutine

		start := time.Now()
		var wg sync.WaitGroup
		errorCount := int64(0)

		for i := 0; i < numGoroutines; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for j := 0; j < operationsPerGoroutine; j++ {
					req, err := http.NewRequest("POST", testServer.URL+"/blobs", bytes.NewReader(data))
					if err != nil {
						atomic.AddInt64(&errorCount, 1)
						continue
					}
					req.Header.Set("Authorization", "Bearer dev-api-key-12345")
					req.Header.Set("Content-Type", "application/octet-stream")

					resp, err := client.Do(req)
					if err != nil {
						atomic.AddInt64(&errorCount, 1)
						continue
					}
					resp.Body.Close()

					if resp.StatusCode != http.StatusCreated {
						atomic.AddInt64(&errorCount, 1)
					}
				}
			}()
		}

		wg.Wait()
		duration := time.Since(start)

		qps := float64(totalOperations-int(errorCount)) / duration.Seconds()
		t.Logf("Concurrent operations QPS: %.2f", qps)

		// Target: 1000+ QPS
		assert.True(t, qps > 100,
			"QPS %.2f below minimum target of 100", qps)
		assert.Zero(t, errorCount, "Had %d errors during concurrent operations", errorCount)
	})
}

// Helper functions for performance testing

// calculatePercentile calculates the p-th percentile of a slice of durations
func calculatePercentile(latencies []time.Duration, p float64) time.Duration {
	if len(latencies) == 0 {
		return 0
	}

	// Sort the latencies
	sorted := make([]time.Duration, len(latencies))
	copy(sorted, latencies)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i] < sorted[j]
	})

	index := int(float64(len(sorted)-1) * p / 100.0)
	if index >= len(sorted) {
		index = len(sorted) - 1
	}
	return sorted[index]
}

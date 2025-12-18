package internal_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rohit-mhatre/blob-storage/internal/api"
	"github.com/rohit-mhatre/blob-storage/internal/hash"
	"github.com/rohit-mhatre/blob-storage/internal/metadata"
	"github.com/rohit-mhatre/blob-storage/internal/observability"
	"github.com/rohit-mhatre/blob-storage/internal/replication"
	"github.com/rohit-mhatre/blob-storage/internal/storage"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFullSystemIntegration tests the complete blob storage system end-to-end
func TestFullSystemIntegration(t *testing.T) {
	// Setup temporary directories
	tempDir := t.TempDir()
	dataDir := filepath.Join(tempDir, "data")
	backupDir := filepath.Join(tempDir, "backups")

	// Initialize components
	logger := logrus.New()
	logger.SetLevel(logrus.ErrorLevel) // Reduce noise in tests

	store, err := storage.NewStorageEngine(dataDir)
	require.NoError(t, err)

	metaStore, err := metadata.NewBoltStore(filepath.Join(dataDir, "metadata.db"))
	require.NoError(t, err)
	defer metaStore.Close()

	hashRing := hash.NewHashRing(10)
	hashRing.AddNode("test-node")

	replicationMgr := replication.NewManager("test-node", store, hashRing, 3, 2, 2, logger)

	auth := api.NewAuthMiddleware(logger)
	auth.SetupDefaultAPIKeys()

	server := api.NewServer(store, metaStore, auth, hashRing, replicationMgr, logger)

	// Create test server
	testServer := httptest.NewServer(server.Router())
	defer testServer.Close()

	client := &http.Client{Timeout: 10 * time.Second}

	// Test data
	testData := []byte("Hello, World! This is test data for integration testing.")
	testTenant := "default-tenant"
	testAPIKey := "dev-api-key-12345"

	// Test 1: Upload blob
	t.Run("UploadBlob", func(t *testing.T) {
		req, err := http.NewRequest("POST", testServer.URL+"/blobs", bytes.NewReader(testData))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+testAPIKey)
		req.Header.Set("Content-Type", "text/plain")

		resp, err := client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusCreated, resp.StatusCode)

		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err)

		hash, ok := response["hash"].(string)
		require.True(t, ok, "Response should contain hash")
		assert.NotEmpty(t, hash)
		assert.Equal(t, "/blobs/"+hash, response["url"])
		assert.Equal(t, float64(len(testData)), response["size"])
	})

	// Test 2: List tenant blobs
	t.Run("ListTenantBlobs", func(t *testing.T) {
		req, err := http.NewRequest("GET", testServer.URL+"/tenant/blobs", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+testAPIKey)

		resp, err := client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var response map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&response)
		require.NoError(t, err)

		assert.Equal(t, testTenant, response["tenant"])
		blobs, ok := response["blobs"].([]interface{})
		require.True(t, ok, "Response should contain blobs array")
		assert.Len(t, blobs, 1)
	})

	// Test 3: Get blob info
	t.Run("GetBlobInfo", func(t *testing.T) {
		// First get the hash from listing
		req, err := http.NewRequest("GET", testServer.URL+"/tenant/blobs", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+testAPIKey)

		resp, err := client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		var listResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&listResp)
		require.NoError(t, err)

		blobs := listResp["blobs"].([]interface{})
		require.Len(t, blobs, 1)

		blob := blobs[0].(map[string]interface{})
		hash := blob["hash"].(string)

		// Now get info
		req, err = http.NewRequest("GET", testServer.URL+"/blobs/"+hash+"/info", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+testAPIKey)

		resp, err = client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)

		var info map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&info)
		require.NoError(t, err)

		assert.Equal(t, hash, info["hash"])
		assert.Equal(t, float64(len(testData)), info["size"])
		assert.Equal(t, "text/plain", info["contentType"])
		assert.Equal(t, testTenant, info["tenantId"])
	})

	// Test 4: Download blob
	t.Run("DownloadBlob", func(t *testing.T) {
		// Get hash first
		req, err := http.NewRequest("GET", testServer.URL+"/tenant/blobs", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+testAPIKey)

		resp, err := client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		var listResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&listResp)
		require.NoError(t, err)

		blobs := listResp["blobs"].([]interface{})
		hash := blobs[0].(map[string]interface{})["hash"].(string)

		// Download
		req, err = http.NewRequest("GET", testServer.URL+"/blobs/"+hash, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+testAPIKey)

		resp, err = client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)
		assert.Equal(t, "text/plain", resp.Header.Get("Content-Type"))

		downloadedData, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		assert.Equal(t, testData, downloadedData)
	})

	// Test 5: Check blob existence
	t.Run("CheckBlobExists", func(t *testing.T) {
		// Get hash first
		req, err := http.NewRequest("GET", testServer.URL+"/tenant/blobs", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+testAPIKey)

		resp, err := client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		var listResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&listResp)
		require.NoError(t, err)

		blobs := listResp["blobs"].([]interface{})
		hash := blobs[0].(map[string]interface{})["hash"].(string)

		// Check exists
		req, err = http.NewRequest("HEAD", testServer.URL+"/blobs/"+hash+"/exists", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+testAPIKey)

		resp, err = client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusOK, resp.StatusCode)

		// Check non-existent blob
		req, err = http.NewRequest("HEAD", testServer.URL+"/blobs/nonexistent/exists", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+testAPIKey)

		resp, err = client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusNotFound, resp.StatusCode)
	})

	// Test 6: Delete blob
	t.Run("DeleteBlob", func(t *testing.T) {
		// Get hash first
		req, err := http.NewRequest("GET", testServer.URL+"/tenant/blobs", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+testAPIKey)

		resp, err := client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		var listResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&listResp)
		require.NoError(t, err)

		blobs := listResp["blobs"].([]interface{})
		hash := blobs[0].(map[string]interface{})["hash"].(string)

		// Delete
		req, err = http.NewRequest("DELETE", testServer.URL+"/blobs/"+hash, nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+testAPIKey)

		resp, err = client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusNoContent, resp.StatusCode)

		// Verify deletion
		req, err = http.NewRequest("GET", testServer.URL+"/tenant/blobs", nil)
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer "+testAPIKey)

		resp, err = client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		var afterDeleteResp map[string]interface{}
		err = json.NewDecoder(resp.Body).Decode(&afterDeleteResp)
		require.NoError(t, err)

		blobsAfter := afterDeleteResp["blobs"].([]interface{})
		assert.Len(t, blobsAfter, 0)
	})

	// Test 7: Authentication failures
	t.Run("Authentication", func(t *testing.T) {
		// No auth header
		req, err := http.NewRequest("POST", testServer.URL+"/blobs", bytes.NewReader(testData))
		require.NoError(t, err)

		resp, err := client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)

		// Invalid API key
		req, err = http.NewRequest("POST", testServer.URL+"/blobs", bytes.NewReader(testData))
		require.NoError(t, err)
		req.Header.Set("Authorization", "Bearer invalid-key")

		resp, err = client.Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()

		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
	})
}

// TestConcurrentOperations tests concurrent blob operations
func TestConcurrentOperations(t *testing.T) {
	tempDir := t.TempDir()
	dataDir := filepath.Join(tempDir, "data")

	store, err := storage.NewStorageEngine(dataDir)
	require.NoError(t, err)

	metaStore, err := metadata.NewBoltStore(filepath.Join(dataDir, "metadata.db"))
	require.NoError(t, err)
	defer metaStore.Close()

	hashRing := hash.NewHashRing(10)
	hashRing.AddNode("test-node")

	replicationMgr := replication.NewManager("test-node", store, hashRing, 3, 2, 2, logrus.New())

	auth := api.NewAuthMiddleware(logrus.New())
	auth.SetupDefaultAPIKeys()

	server := api.NewServer(store, metaStore, auth, hashRing, replicationMgr, logrus.New())

	testServer := httptest.NewServer(server.Router())
	defer testServer.Close()

	client := &http.Client{Timeout: 30 * time.Second}

	const numGoroutines = 10
	const operationsPerGoroutine = 5

	var wg sync.WaitGroup
	errorChan := make(chan error, numGoroutines*operationsPerGoroutine)

	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		go func(goroutineID int) {
			defer wg.Done()

			for j := 0; j < operationsPerGoroutine; j++ {
				// Upload
				data := []byte(fmt.Sprintf("Concurrent test data from goroutine %d operation %d", goroutineID, j))
				req, err := http.NewRequest("POST", testServer.URL+"/blobs", bytes.NewReader(data))
				if err != nil {
					errorChan <- err
					continue
				}
				req.Header.Set("Authorization", "Bearer dev-api-key-12345")
				req.Header.Set("Content-Type", "text/plain")

				resp, err := client.Do(req)
				if err != nil {
					errorChan <- err
					continue
				}

				if resp.StatusCode != http.StatusCreated {
					body, _ := io.ReadAll(resp.Body)
					errorChan <- fmt.Errorf("unexpected status %d: %s", resp.StatusCode, string(body))
				}
				resp.Body.Close()
			}
		}(i)
	}

	wg.Wait()
	close(errorChan)

	// Check for errors
	var errors []error
	for err := range errorChan {
		errors = append(errors, err)
	}

	assert.Empty(t, errors, "No errors should occur in concurrent operations")

	// Verify all blobs were stored
	req, err := http.NewRequest("GET", testServer.URL+"/tenant/blobs", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer dev-api-key-12345")

	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)

	var listResp map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&listResp)
	require.NoError(t, err)

	blobs := listResp["blobs"].([]interface{})
	assert.Len(t, blobs, numGoroutines*operationsPerGoroutine)
}

// TestMultiTenantIsolation tests that tenants are properly isolated
func TestMultiTenantIsolation(t *testing.T) {
	tempDir := t.TempDir()
	dataDir := filepath.Join(tempDir, "data")

	store, err := storage.NewStorageEngine(dataDir)
	require.NoError(t, err)

	metaStore, err := metadata.NewBoltStore(filepath.Join(dataDir, "metadata.db"))
	require.NoError(t, err)
	defer metaStore.Close()

	hashRing := hash.NewHashRing(10)
	hashRing.AddNode("test-node")

	replicationMgr := replication.NewManager("test-node", store, hashRing, 3, 2, 2, logrus.New())

	auth := api.NewAuthMiddleware(logrus.New())
	// Add multiple tenants
	auth.AddAPIKey("tenant1-key", "tenant1")
	auth.AddAPIKey("tenant2-key", "tenant2")

	server := api.NewServer(store, metaStore, auth, hashRing, replicationMgr, logrus.New())

	testServer := httptest.NewServer(server.Router())
	defer testServer.Close()

	client := &http.Client{Timeout: 10 * time.Second}

	// Tenant 1 uploads
	tenant1Data := []byte("Tenant 1 data")
	req, err := http.NewRequest("POST", testServer.URL+"/blobs", bytes.NewReader(tenant1Data))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer tenant1-key")
	req.Header.Set("Content-Type", "text/plain")

	resp, err := client.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	resp.Body.Close()

	// Tenant 2 uploads
	tenant2Data := []byte("Tenant 2 data")
	req, err = http.NewRequest("POST", testServer.URL+"/blobs", bytes.NewReader(tenant2Data))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer tenant2-key")
	req.Header.Set("Content-Type", "text/plain")

	resp, err = client.Do(req)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, resp.StatusCode)
	resp.Body.Close()

	// Tenant 1 can only see their blobs
	req, err = http.NewRequest("GET", testServer.URL+"/tenant/blobs", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer tenant1-key")

	resp, err = client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	var tenant1Resp map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&tenant1Resp)
	require.NoError(t, err)

	tenant1Blobs := tenant1Resp["blobs"].([]interface{})
	assert.Len(t, tenant1Blobs, 1)
	assert.Equal(t, "tenant1", tenant1Blobs[0].(map[string]interface{})["tenantId"])

	// Tenant 2 can only see their blobs
	req, err = http.NewRequest("GET", testServer.URL+"/tenant/blobs", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer tenant2-key")

	resp, err = client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	var tenant2Resp map[string]interface{}
	err = json.NewDecoder(resp.Body).Decode(&tenant2Resp)
	require.NoError(t, err)

	tenant2Blobs := tenant2Resp["blobs"].([]interface{})
	assert.Len(t, tenant2Blobs, 1)
	assert.Equal(t, "tenant2", tenant2Blobs[0].(map[string]interface{})["tenantId"])
}

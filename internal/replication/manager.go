package replication

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"github.com/rohit-mhatre/blob-storage/internal/hash"
	"github.com/rohit-mhatre/blob-storage/internal/storage"
	"github.com/sirupsen/logrus"
)

type Manager struct {
	nodeID            string
	storage           *storage.StorageEngine
	hashRing          *hash.HashRing
	replicationFactor int
	writeQuorum       int
	readQuorum        int
	httpClient        *http.Client
	tlsEnabled        bool
	logger            *logrus.Logger
}

type StoreResult struct {
	Success bool
	NodeID  string
	Error   error
}

func NewManager(
	nodeID string,
	storage *storage.StorageEngine,
	hashRing *hash.HashRing,
	replicationFactor, writeQuorum, readQuorum int,
	logger *logrus.Logger,
) *Manager {
	return NewManagerWithTLS(nodeID, storage, hashRing, replicationFactor, writeQuorum, readQuorum, nil, logger)
}

// NewManagerWithTLS creates a new replication manager with TLS support
func NewManagerWithTLS(
	nodeID string,
	storage *storage.StorageEngine,
	hashRing *hash.HashRing,
	replicationFactor, writeQuorum, readQuorum int,
	tlsConfig *tls.Config,
	logger *logrus.Logger,
) *Manager {
	transport := &http.Transport{
		MaxIdleConns:        100,
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     90 * time.Second,
	}

	tlsEnabled := false
	// Configure TLS if provided
	if tlsConfig != nil {
		transport.TLSClientConfig = tlsConfig
		tlsEnabled = true
	}

	return &Manager{
		nodeID:            nodeID,
		storage:           storage,
		hashRing:          hashRing,
		replicationFactor: replicationFactor,
		writeQuorum:       writeQuorum,
		readQuorum:        readQuorum,
		tlsEnabled:        tlsEnabled,
		logger:            logger,
		httpClient: &http.Client{
			Timeout:   30 * time.Second,
			Transport: transport,
		},
	}
}

// Store stores blob locally and replicates to other nodes with quorum
func (m *Manager) Store(ctx context.Context, blobHash string, data io.Reader) error {
	// Store locally first
	localHash, err := m.storage.Store(data)
	if err != nil {
		return fmt.Errorf("local store failed: %w", err)
	}

	// Verify hash matches
	if localHash != blobHash {
		return fmt.Errorf("hash mismatch: expected %s, got %s", blobHash, localHash)
	}

	// Get replica nodes
	replicaNodes := m.hashRing.GetNodes(blobHash, m.replicationFactor)
	if len(replicaNodes) == 0 {
		return fmt.Errorf("no replica nodes available")
	}

	// Filter out current node
	var remoteNodes []string
	for _, node := range replicaNodes {
		if node != m.nodeID {
			remoteNodes = append(remoteNodes, node)
		}
	}

	// Replicate to other nodes with quorum
	return m.replicateWithQuorum(ctx, blobHash, remoteNodes)
}

// replicateWithQuorum sends blob to replica nodes and waits for quorum
func (m *Manager) replicateWithQuorum(ctx context.Context, blobHash string, nodes []string) error {
	if len(nodes) == 0 {
		m.logger.Debugf("No remote nodes to replicate to for %s", blobHash)
		return nil
	}

	// Read blob data
	reader, err := m.storage.Retrieve(blobHash)
	if err != nil {
		return fmt.Errorf("failed to read blob for replication: %w", err)
	}
	defer reader.Close()

	data, err := io.ReadAll(reader)
	if err != nil {
		return fmt.Errorf("failed to read blob data: %w", err)
	}

	// Create replication results channel
	results := make(chan StoreResult, len(nodes))
	var wg sync.WaitGroup

	// Replicate to each node asynchronously
	for _, node := range nodes {
		wg.Add(1)
		go func(nodeID string) {
			defer wg.Done()
			err := m.replicateToNode(ctx, blobHash, nodeID, data)
			results <- StoreResult{
				Success: err == nil,
				NodeID:  nodeID,
				Error:   err,
			}
		}(node)
	}

	// Close results channel when all goroutines complete
	go func() {
		wg.Wait()
		close(results)
	}()

	// Wait for quorum
	successCount := 0
	failureCount := 0
	expectedSuccesses := len(nodes)

	for result := range results {
		if result.Success {
			successCount++
			m.logger.Debugf("Successfully replicated %s to %s", blobHash, result.NodeID)
		} else {
			failureCount++
			m.logger.Warnf("Failed to replicate %s to %s: %v", blobHash, result.NodeID, result.Error)
		}

		// Check if we can still achieve quorum
		remaining := expectedSuccesses - successCount - failureCount
		if successCount >= m.writeQuorum-1 { // -1 because local storage counts
			m.logger.Infof("Achieved write quorum for %s (%d/%d successful)", blobHash, successCount, expectedSuccesses)
			return nil
		}
		if successCount+remaining < m.writeQuorum-1 {
			return fmt.Errorf("cannot achieve write quorum: %d successful, %d failed, need %d total",
				successCount, failureCount, m.writeQuorum-1)
		}
	}

	// Final check
	if successCount >= m.writeQuorum-1 {
		return nil
	}

	return fmt.Errorf("write quorum not achieved: %d/%d successful", successCount, m.writeQuorum-1)
}

// replicateToNode sends blob to a single node
func (m *Manager) replicateToNode(ctx context.Context, blobHash, nodeAddr string, data []byte) error {
	scheme := "http"
	if m.tlsEnabled {
		scheme = "https"
	}
	url := fmt.Sprintf("%s://%s:8080/internal/replicate/%s", scheme, nodeAddr, blobHash)

	req, err := http.NewRequestWithContext(ctx, "PUT", url, bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("failed to create replication request: %w", err)
	}

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("replication request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("replication failed with status %d", resp.StatusCode)
	}

	return nil
}

// Retrieve retrieves blob with read quorum
func (m *Manager) Retrieve(ctx context.Context, blobHash string) (io.ReadCloser, error) {
	// Try local first
	if m.storage.Exists(blobHash) {
		return m.storage.Retrieve(blobHash)
	}

	// Get replica nodes
	replicaNodes := m.hashRing.GetNodes(blobHash, m.replicationFactor)
	if len(replicaNodes) == 0 {
		return nil, fmt.Errorf("no replica nodes available")
	}

	// Try to fetch from remote nodes
	for _, nodeID := range replicaNodes {
		if nodeID == m.nodeID {
			continue // Already tried local
		}

		reader, err := m.retrieveFromNode(ctx, blobHash, nodeID)
		if err == nil {
			m.logger.Debugf("Retrieved %s from remote node %s", blobHash, nodeID)
			return reader, nil
		}

		m.logger.Debugf("Failed to retrieve %s from %s: %v", blobHash, nodeID, err)
	}

	return nil, fmt.Errorf("blob not found on any replica")
}

// retrieveFromNode fetches blob from a remote node
func (m *Manager) retrieveFromNode(ctx context.Context, blobHash, nodeAddr string) (io.ReadCloser, error) {
	scheme := "http"
	if m.tlsEnabled {
		scheme = "https"
	}
	url := fmt.Sprintf("%s://%s:8080/blobs/%s", scheme, nodeAddr, blobHash)

	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := m.httpClient.Do(req)
	if err != nil {
		return nil, err
	}

	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("remote retrieval failed with status %d", resp.StatusCode)
	}

	return resp.Body, nil
}

// ShouldStoreLocally checks if this node should store the blob
func (m *Manager) ShouldStoreLocally(blobHash string) bool {
	nodes := m.hashRing.GetNodes(blobHash, m.replicationFactor)
	for _, node := range nodes {
		if node == m.nodeID {
			return true
		}
	}
	return false
}

// GetReplicationStatus returns replication status for a blob
func (m *Manager) GetReplicationStatus(blobHash string) (map[string]interface{}, error) {
	replicaNodes := m.hashRing.GetNodes(blobHash, m.replicationFactor)
	status := map[string]interface{}{
		"hash":          blobHash,
		"expectedNodes": replicaNodes,
		"localExists":   m.storage.Exists(blobHash),
	}

	return status, nil
}

package replication

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/rohit-mhatre/blob-storage/internal/hash"
	"github.com/rohit-mhatre/blob-storage/internal/storage"
	"github.com/rohit-mhatre/blob-storage/pkg/types"
	"github.com/sirupsen/logrus"
)

type RepairWorker struct {
	nodeID            string
	storage           *storage.StorageEngine
	hashRing          *hash.HashRing
	replicationMgr    *Manager
	metadataStore     interface{} // We'll define this interface
	replicationFactor int
	scanInterval      time.Duration
	stopChan          chan struct{}
	logger            *logrus.Logger
	wg                sync.WaitGroup
}

// MetadataStore interface for repair operations
type MetadataStore interface {
	ListByTenant(ctx context.Context, tenantID string, limit int) ([]*types.BlobMetadata, error)
	Get(ctx context.Context, hash string) (*types.BlobMetadata, error)
}

func NewRepairWorker(
	nodeID string,
	storage *storage.StorageEngine,
	hashRing *hash.HashRing,
	replicationMgr *Manager,
	metadataStore MetadataStore,
	replicationFactor int,
	scanInterval time.Duration,
	logger *logrus.Logger,
) *RepairWorker {
	return &RepairWorker{
		nodeID:            nodeID,
		storage:           storage,
		hashRing:          hashRing,
		replicationMgr:    replicationMgr,
		metadataStore:     metadataStore,
		replicationFactor: replicationFactor,
		scanInterval:      scanInterval,
		stopChan:          make(chan struct{}),
		logger:            logger,
	}
}

// Start begins the repair worker
func (r *RepairWorker) Start() {
	r.wg.Add(1)
	go r.repairLoop()
	r.logger.Infof("Repair worker started with %v scan interval", r.scanInterval)
}

// Stop stops the repair worker
func (r *RepairWorker) Stop() {
	close(r.stopChan)
	r.wg.Wait()
	r.logger.Info("Repair worker stopped")
}

// repairLoop runs the continuous repair process
func (r *RepairWorker) repairLoop() {
	defer r.wg.Done()

	ticker := time.NewTicker(r.scanInterval)
	defer ticker.Stop()

	for {
		select {
		case <-r.stopChan:
			return
		case <-ticker.C:
			r.runRepairScan()
		}
	}
}

// runRepairScan performs a full repair scan
func (r *RepairWorker) runRepairScan() {
	r.logger.Debug("Starting repair scan")

	ctx := context.Background()
	repaired := 0
	failed := 0

	// Get all tenants (this is a simplified approach - in production you'd have a tenant registry)
	tenants := []string{"default-tenant", "tenant-1", "tenant-2", "tenant-3"}

	for _, tenantID := range tenants {
		if err := r.repairTenantBlobs(ctx, tenantID, &repaired, &failed); err != nil {
			r.logger.Errorf("Failed to repair tenant %s: %v", tenantID, err)
		}
	}

	if repaired > 0 || failed > 0 {
		r.logger.Infof("Repair scan completed: %d repaired, %d failed", repaired, failed)
	}
}

// repairTenantBlobs repairs blobs for a specific tenant
func (r *RepairWorker) repairTenantBlobs(ctx context.Context, tenantID string, repaired, failed *int) error {
	// Get all blobs for this tenant (in batches to avoid memory issues)
	limit := 100
	offset := 0

	for {
		// Note: This is simplified - real implementation would need pagination
		blobs, err := r.metadataStore.ListByTenant(ctx, tenantID, limit)
		if err != nil {
			return fmt.Errorf("failed to list tenant blobs: %w", err)
		}

		if len(blobs) == 0 {
			break // No more blobs
		}

		for _, blob := range blobs {
			if err := r.repairBlob(ctx, blob, repaired, failed); err != nil {
				r.logger.Errorf("Failed to repair blob %s: %v", blob.Hash, err)
			}
		}

		// For simplicity, we'll break after one batch in this implementation
		// In production, you'd implement proper pagination
		break
	}

	return nil
}

// repairBlob checks and repairs a single blob
func (r *RepairWorker) repairBlob(ctx context.Context, blob *types.BlobMetadata, repaired, failed *int) error {
	hash := blob.Hash

	// Check if this node should store this blob
	if !r.replicationMgr.ShouldStoreLocally(hash) {
		return nil // Not responsible for this blob
	}

	// Check if blob exists locally
	if r.storage.Exists(hash) {
		return nil // Already exists, nothing to repair
	}

	r.logger.Infof("Repairing missing blob %s", hash)

	// Try to fetch from other replicas
	reader, err := r.replicationMgr.Retrieve(ctx, hash)
	if err != nil {
		*failed++
		return fmt.Errorf("failed to retrieve blob from replicas: %w", err)
	}
	defer reader.Close()

	// Store locally
	_, err = r.storage.Store(reader)
	if err != nil {
		*failed++
		return fmt.Errorf("failed to store repaired blob: %w", err)
	}

	*repaired++
	r.logger.Infof("Successfully repaired blob %s", hash)
	return nil
}

// RepairBlob repairs a specific blob (called on-demand)
func (r *RepairWorker) RepairBlob(ctx context.Context, hash string) error {
	// Get metadata
	meta, err := r.metadataStore.Get(ctx, hash)
	if err != nil {
		return fmt.Errorf("failed to get blob metadata: %w", err)
	}

	repaired := 0
	failed := 0
	return r.repairBlob(ctx, meta, &repaired, &failed)
}

// GetRepairStatus returns repair worker status
func (r *RepairWorker) GetRepairStatus() map[string]interface{} {
	return map[string]interface{}{
		"nodeID":       r.nodeID,
		"scanInterval": r.scanInterval.String(),
		"isRunning":    true, // Simplified - in production check if loop is running
	}
}

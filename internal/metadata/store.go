package metadata

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/rohit-mhatre/blob-storage/pkg/types"
	"go.etcd.io/bbolt"
)

// Store provides persistent metadata storage
type Store interface {
	Put(ctx context.Context, meta *types.BlobMetadata) error
	Get(ctx context.Context, hash string) (*types.BlobMetadata, error)
	Delete(ctx context.Context, hash string) error
	ListByTenant(ctx context.Context, tenantID string, limit int) ([]*types.BlobMetadata, error)
	Close() error
}

// BoltStore implements Store using BoltDB
type BoltStore struct {
	db *bbolt.DB
}

// NewBoltStore creates a new BoltDB-backed metadata store
func NewBoltStore(dbPath string) (*BoltStore, error) {
	db, err := bbolt.Open(dbPath, 0600, &bbolt.Options{Timeout: 1 * time.Second})
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	// Initialize buckets
	err = db.Update(func(tx *bbolt.Tx) error {
		_, err := tx.CreateBucketIfNotExists([]byte("blobs"))
		if err != nil {
			return fmt.Errorf("failed to create blobs bucket: %w", err)
		}
		_, err = tx.CreateBucketIfNotExists([]byte("tenants"))
		if err != nil {
			return fmt.Errorf("failed to create tenants bucket: %w", err)
		}
		return nil
	})
	if err != nil {
		db.Close()
		return nil, err
	}

	return &BoltStore{db: db}, nil
}

// Put stores blob metadata
func (s *BoltStore) Put(ctx context.Context, meta *types.BlobMetadata) error {
	if meta.CreatedAt.IsZero() {
		meta.CreatedAt = time.Now()
	}

	data, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("failed to marshal metadata: %w", err)
	}

	return s.db.Update(func(tx *bbolt.Tx) error {
		blobs := tx.Bucket([]byte("blobs"))
		if err := blobs.Put([]byte(meta.Hash), data); err != nil {
			return fmt.Errorf("failed to store blob metadata: %w", err)
		}

		// Store reference in tenant bucket for efficient listing
		tenants := tx.Bucket([]byte("tenants"))
		tenantBucket, err := tenants.CreateBucketIfNotExists([]byte(meta.TenantID))
		if err != nil {
			return fmt.Errorf("failed to create tenant bucket: %w", err)
		}

		if err := tenantBucket.Put([]byte(meta.Hash), []byte(meta.CreatedAt.Format(time.RFC3339))); err != nil {
			return fmt.Errorf("failed to store tenant reference: %w", err)
		}

		return nil
	})
}

// Get retrieves blob metadata by hash
func (s *BoltStore) Get(ctx context.Context, hash string) (*types.BlobMetadata, error) {
	var meta types.BlobMetadata

	err := s.db.View(func(tx *bbolt.Tx) error {
		blobs := tx.Bucket([]byte("blobs"))
		data := blobs.Get([]byte(hash))
		if data == nil {
			return fmt.Errorf("blob not found")
		}

		if err := json.Unmarshal(data, &meta); err != nil {
			return fmt.Errorf("failed to unmarshal metadata: %w", err)
		}

		return nil
	})

	if err != nil {
		return nil, err
	}

	return &meta, nil
}

// Delete removes blob metadata
func (s *BoltStore) Delete(ctx context.Context, hash string) error {
	// First get the metadata to know which tenant bucket to update
	meta, err := s.Get(ctx, hash)
	if err != nil {
		return err // Return original error if blob doesn't exist
	}

	return s.db.Update(func(tx *bbolt.Tx) error {
		blobs := tx.Bucket([]byte("blobs"))
		if err := blobs.Delete([]byte(hash)); err != nil {
			return fmt.Errorf("failed to delete blob metadata: %w", err)
		}

		// Remove from tenant bucket
		tenants := tx.Bucket([]byte("tenants"))
		tenantBucket := tenants.Bucket([]byte(meta.TenantID))
		if tenantBucket != nil {
			if err := tenantBucket.Delete([]byte(hash)); err != nil {
				return fmt.Errorf("failed to delete tenant reference: %w", err)
			}
		}

		return nil
	})
}

// ListByTenant returns blobs for a specific tenant, ordered by creation time (newest first)
func (s *BoltStore) ListByTenant(ctx context.Context, tenantID string, limit int) ([]*types.BlobMetadata, error) {
	var results []*types.BlobMetadata

	err := s.db.View(func(tx *bbolt.Tx) error {
		tenants := tx.Bucket([]byte("tenants"))
		tenantBucket := tenants.Bucket([]byte(tenantID))
		if tenantBucket == nil {
			return nil // No blobs for this tenant
		}

		blobs := tx.Bucket([]byte("blobs"))

		// Collect all hashes with their timestamps for sorting
		type hashTime struct {
			hash string
			time time.Time
		}

		var hashTimes []hashTime
		cursor := tenantBucket.Cursor()
		for k, v := cursor.First(); k != nil; k, v = cursor.Next() {
			timestamp, err := time.Parse(time.RFC3339, string(v))
			if err != nil {
				continue // Skip invalid timestamps
			}
			hashTimes = append(hashTimes, hashTime{string(k), timestamp})
		}

		// Sort by creation time (newest first) - simple bubble sort for small datasets
		for i := 0; i < len(hashTimes)-1; i++ {
			for j := 0; j < len(hashTimes)-i-1; j++ {
				if hashTimes[j].time.Before(hashTimes[j+1].time) {
					hashTimes[j], hashTimes[j+1] = hashTimes[j+1], hashTimes[j]
				}
			}
		}

		// Apply limit
		if limit > 0 && len(hashTimes) > limit {
			hashTimes = hashTimes[:limit]
		}

		// Fetch full metadata for each hash
		for _, ht := range hashTimes {
			data := blobs.Get([]byte(ht.hash))
			if data == nil {
				continue // Skip if blob metadata is missing
			}

			var meta types.BlobMetadata
			if err := json.Unmarshal(data, &meta); err != nil {
				continue // Skip invalid metadata
			}

			results = append(results, &meta)
		}

		return nil
	})

	return results, err
}

// Close closes the database
func (s *BoltStore) Close() error {
	return s.db.Close()
}

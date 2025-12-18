package quota

import (
	"context"
	"fmt"
	"sync"

	"github.com/rohit-mhatre/blob-storage/internal/metadata"
	"github.com/sirupsen/logrus"
)

// Manager manages per-tenant storage quotas
type Manager struct {
	store         quotaStore
	defaultQuota  int64 // Default quota in bytes
	quotas        map[string]int64 // tenantID -> quota in bytes
	usage         map[string]int64 // tenantID -> current usage in bytes
	mutex         sync.RWMutex
	logger        *logrus.Logger
}

// quotaStore interface for storing quota information
type quotaStore interface {
	GetTenantUsage(ctx context.Context, tenantID string) (int64, error)
	ListTenants(ctx context.Context) ([]string, error)
}

// NewManager creates a new quota manager
func NewManager(metaStore metadata.Store, defaultQuota int64, logger *logrus.Logger) *Manager {
	store := &metadataQuotaStore{store: metaStore}
	mgr := &Manager{
		store:        store,
		defaultQuota: defaultQuota,
		quotas:       make(map[string]int64),
		usage:        make(map[string]int64),
		logger:       logger,
	}

	// Load initial usage
	go mgr.loadUsage(context.Background())

	return mgr
}

// metadataQuotaStore implements quotaStore using metadata store
type metadataQuotaStore struct {
	store metadata.Store
}

func (s *metadataQuotaStore) GetTenantUsage(ctx context.Context, tenantID string) (int64, error) {
	blobs, err := s.store.ListByTenant(ctx, tenantID, 0, 0) // Get all blobs
	if err != nil {
		return 0, fmt.Errorf("failed to list tenant blobs: %w", err)
	}

	var totalSize int64
	for _, blob := range blobs {
		totalSize += blob.Size
	}

	return totalSize, nil
}

func (s *metadataQuotaStore) ListTenants(ctx context.Context) ([]string, error) {
	// Note: This is a simplified implementation
	// In production, you'd maintain a separate tenant list or query metadata store
	return []string{}, nil // Return empty for now
}

// SetQuota sets the quota for a tenant
func (m *Manager) SetQuota(tenantID string, quota int64) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	if quota < 0 {
		return fmt.Errorf("quota cannot be negative")
	}

	m.quotas[tenantID] = quota
	m.logger.Infof("Set quota for tenant %s: %d bytes", tenantID, quota)

	return nil
}

// GetQuota returns the quota for a tenant (or default if not set)
func (m *Manager) GetQuota(tenantID string) int64 {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	if quota, ok := m.quotas[tenantID]; ok {
		return quota
	}

	return m.defaultQuota
}

// GetUsage returns the current usage for a tenant
func (m *Manager) GetUsage(ctx context.Context, tenantID string) (int64, error) {
	m.mutex.RLock()
	cachedUsage, cached := m.usage[tenantID]
	m.mutex.RUnlock()

	// Use cached value if available and recent (could add TTL here)
	if cached {
		return cachedUsage, nil
	}

	// Load usage from metadata store
	usage, err := m.store.GetTenantUsage(ctx, tenantID)
	if err != nil {
		return 0, fmt.Errorf("failed to get tenant usage: %w", err)
	}

	// Cache usage
	m.mutex.Lock()
	m.usage[tenantID] = usage
	m.mutex.Unlock()

	return usage, nil
}

// CheckQuota checks if a tenant has enough quota for the requested size
func (m *Manager) CheckQuota(ctx context.Context, tenantID string, requestedSize int64) error {
	quota := m.GetQuota(tenantID)
	if quota == 0 {
		// Unlimited quota (0 means unlimited)
		return nil
	}

	usage, err := m.GetUsage(ctx, tenantID)
	if err != nil {
		return fmt.Errorf("failed to get tenant usage: %w", err)
	}

	if usage+requestedSize > quota {
		return &QuotaExceededError{
			TenantID:      tenantID,
			Usage:         usage,
			Quota:         quota,
			RequestedSize: requestedSize,
		}
	}

	return nil
}

// UpdateUsage updates the cached usage for a tenant
func (m *Manager) UpdateUsage(tenantID string, sizeDelta int64) {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	currentUsage := m.usage[tenantID]
	newUsage := currentUsage + sizeDelta

	if newUsage < 0 {
		newUsage = 0 // Don't allow negative usage
	}

	m.usage[tenantID] = newUsage
	m.logger.Debugf("Updated usage for tenant %s: %d -> %d bytes", tenantID, currentUsage, newUsage)
}

// loadUsage loads usage for all tenants from metadata store
func (m *Manager) loadUsage(ctx context.Context) {
	// In production, you'd periodically refresh usage from metadata store
	// For now, we load on-demand in GetUsage
}

// GetQuotaInfo returns quota information for a tenant
func (m *Manager) GetQuotaInfo(ctx context.Context, tenantID string) (*QuotaInfo, error) {
	quota := m.GetQuota(tenantID)
	usage, err := m.GetUsage(ctx, tenantID)
	if err != nil {
		return nil, fmt.Errorf("failed to get tenant usage: %w", err)
	}

	return &QuotaInfo{
		TenantID:    tenantID,
		Quota:       quota,
		Usage:       usage,
		Available:   quota - usage,
		Percentage:  float64(usage) / float64(quota) * 100,
	}, nil
}

// QuotaInfo contains quota information for a tenant
type QuotaInfo struct {
	TenantID   string  `json:"tenantId"`
	Quota      int64   `json:"quota"`
	Usage      int64   `json:"usage"`
	Available  int64   `json:"available"`
	Percentage float64 `json:"percentage"`
}

// QuotaExceededError is returned when a tenant exceeds their quota
type QuotaExceededError struct {
	TenantID      string
	Usage         int64
	Quota         int64
	RequestedSize int64
}

func (e *QuotaExceededError) Error() string {
	return fmt.Sprintf("quota exceeded for tenant %s: usage %d bytes, quota %d bytes, requested %d bytes",
		e.TenantID, e.Usage, e.Quota, e.RequestedSize)
}


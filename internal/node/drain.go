package node

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

// DrainManager manages node draining for rolling updates
type DrainManager struct {
	nodeID      string
	draining    bool
	drained     bool
	mutex       sync.RWMutex
	logger      *logrus.Logger
	drainGracePeriod time.Duration
}

// NewDrainManager creates a new drain manager
func NewDrainManager(nodeID string, logger *logrus.Logger) *DrainManager {
	return &DrainManager{
		nodeID:           nodeID,
		drainGracePeriod: 5 * time.Minute, // Default grace period
		logger:           logger,
	}
}

// StartDraining starts the draining process for this node
func (d *DrainManager) StartDraining(gracePeriod time.Duration) error {
	d.mutex.Lock()
	defer d.mutex.Unlock()

	if d.draining {
		return fmt.Errorf("node %s is already draining", d.nodeID)
	}

	if d.drained {
		return fmt.Errorf("node %s is already drained", d.nodeID)
	}

	d.draining = true
	if gracePeriod > 0 {
		d.drainGracePeriod = gracePeriod
	}

	d.logger.Infof("Started draining node %s with grace period %v", d.nodeID, d.drainGracePeriod)

	// Start drain timeout
	go d.drainTimeout()

	return nil
}

// StopDraining stops the draining process (abort drain)
func (d *DrainManager) StopDraining() error {
	d.mutex.Lock()
	defer d.mutex.Unlock()

	if !d.draining {
		return fmt.Errorf("node %s is not draining", d.nodeID)
	}

	d.draining = false
	d.logger.Infof("Stopped draining node %s", d.nodeID)

	return nil
}

// CompleteDrain marks the node as fully drained
func (d *DrainManager) CompleteDrain() error {
	d.mutex.Lock()
	defer d.mutex.Unlock()

	if !d.draining {
		return fmt.Errorf("node %s is not draining", d.nodeID)
	}

	d.draining = false
	d.drained = true

	d.logger.Infof("Completed draining node %s", d.nodeID)

	return nil
}

// ResetDrain resets the drain state (for testing or after maintenance)
func (d *DrainManager) ResetDrain() {
	d.mutex.Lock()
	defer d.mutex.Unlock()

	d.draining = false
	d.drained = false
	d.logger.Infof("Reset drain state for node %s", d.nodeID)
}

// IsDraining returns whether the node is currently draining
func (d *DrainManager) IsDraining() bool {
	d.mutex.RLock()
	defer d.mutex.RUnlock()
	return d.draining
}

// IsDrained returns whether the node is fully drained
func (d *DrainManager) IsDrained() bool {
	d.mutex.RLock()
	defer d.mutex.RUnlock()
	return d.drained
}

// ShouldAcceptRequests returns whether the node should accept new requests
func (d *DrainManager) ShouldAcceptRequests() bool {
	d.mutex.RLock()
	defer d.mutex.RUnlock()
	return !d.draining && !d.drained
}

// ShouldAcceptWrites returns whether the node should accept new writes
func (d *DrainManager) ShouldAcceptWrites() bool {
	d.mutex.RLock()
	defer d.mutex.RUnlock()
	// During draining, stop accepting new writes but allow reads
	return !d.draining && !d.drained
}

// GetDrainStatus returns the current drain status
func (d *DrainManager) GetDrainStatus() DrainStatus {
	d.mutex.RLock()
	defer d.mutex.RUnlock()

	return DrainStatus{
		NodeID:        d.nodeID,
		Draining:      d.draining,
		Drained:       d.drained,
		GracePeriod:   d.drainGracePeriod,
		ShouldAcceptRequests: !d.draining && !d.drained,
		ShouldAcceptWrites:   !d.draining && !d.drained,
	}
}

// DrainStatus contains drain status information
type DrainStatus struct {
	NodeID             string        `json:"nodeId"`
	Draining           bool          `json:"draining"`
	Drained            bool          `json:"drained"`
	GracePeriod        time.Duration `json:"gracePeriod"`
	ShouldAcceptRequests bool        `json:"shouldAcceptRequests"`
	ShouldAcceptWrites   bool        `json:"shouldAcceptWrites"`
}

// drainTimeout automatically completes drain after grace period
func (d *DrainManager) drainTimeout() {
	time.Sleep(d.drainGracePeriod)

	d.mutex.Lock()
	if d.draining {
		d.draining = false
		d.drained = true
		d.logger.Infof("Drain grace period expired for node %s, marking as drained", d.nodeID)
	}
	d.mutex.Unlock()
}

// WaitForDrainCompletion waits until drain is complete or context is cancelled
func (d *DrainManager) WaitForDrainCompletion(ctx context.Context) error {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if d.IsDrained() {
				return nil
			}
			if !d.IsDraining() {
				return fmt.Errorf("drain was stopped")
			}
		}
	}
}


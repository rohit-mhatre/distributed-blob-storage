package observability

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/sirupsen/logrus"
)

// AuditEvent represents an auditable event
type AuditEvent struct {
	Timestamp   time.Time         `json:"timestamp"`
	EventType   string            `json:"event_type"`
	UserID      string            `json:"user_id,omitempty"`
	TenantID    string            `json:"tenant_id,omitempty"`
	Resource    string            `json:"resource,omitempty"`
	Action      string            `json:"action"`
	Status      string            `json:"status"`
	IPAddress   string            `json:"ip_address,omitempty"`
	UserAgent   string            `json:"user_agent,omitempty"`
	Details     map[string]interface{} `json:"details,omitempty"`
	RequestID   string            `json:"request_id,omitempty"`
	Duration    time.Duration     `json:"duration,omitempty"`
}

// AuditLogger provides structured audit logging
type AuditLogger struct {
	logger   *logrus.Logger
	file     *os.File
	mutex    sync.Mutex
	enabled  bool
	logFile  string
	maxSize  int64 // Maximum log file size in bytes
}

// NewAuditLogger creates a new audit logger
func NewAuditLogger(logFile string, maxSize int64, enabled bool) (*AuditLogger, error) {
	logger := logrus.New()
	logger.SetFormatter(&logrus.JSONFormatter{
		TimestampFormat: time.RFC3339,
	})

	var file *os.File
	var err error

	if enabled && logFile != "" {
		file, err = os.OpenFile(logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
		if err != nil {
			return nil, fmt.Errorf("failed to open audit log file: %w", err)
		}
		logger.SetOutput(file)
	} else {
		logger.SetOutput(os.Stdout)
	}

	return &AuditLogger{
		logger:  logger,
		file:    file,
		enabled: enabled,
		logFile: logFile,
		maxSize: maxSize,
	}, nil
}

// LogEvent logs an audit event
func (a *AuditLogger) LogEvent(event *AuditEvent) {
	if !a.enabled {
		return
	}

	a.mutex.Lock()
	defer a.mutex.Unlock()

	// Rotate log file if it exceeds max size
	if a.file != nil && a.maxSize > 0 {
		if stat, err := a.file.Stat(); err == nil && stat.Size() > a.maxSize {
			a.rotateLog()
		}
	}

	// Convert duration to nanoseconds for JSON serialization
	eventData := map[string]interface{}{
		"timestamp":   event.Timestamp.Format(time.RFC3339),
		"event_type":  event.EventType,
		"action":      event.Action,
		"status":      event.Status,
		"request_id":  event.RequestID,
	}

	if event.UserID != "" {
		eventData["user_id"] = event.UserID
	}
	if event.TenantID != "" {
		eventData["tenant_id"] = event.TenantID
	}
	if event.Resource != "" {
		eventData["resource"] = event.Resource
	}
	if event.IPAddress != "" {
		eventData["ip_address"] = event.IPAddress
	}
	if event.UserAgent != "" {
		eventData["user_agent"] = event.UserAgent
	}
	if event.Duration > 0 {
		eventData["duration_ms"] = event.Duration.Milliseconds()
	}
	if len(event.Details) > 0 {
		eventData["details"] = event.Details
	}

	a.logger.WithFields(eventData).Info("audit_event")
}

// LogAPIRequest logs an API request event
func (a *AuditLogger) LogAPIRequest(tenantID, userID, method, path, ipAddress, userAgent, requestID string, statusCode int, duration time.Duration) {
	status := "success"
	if statusCode >= 400 {
		status = "error"
	}

	event := &AuditEvent{
		Timestamp: time.Now(),
		EventType: "api_request",
		UserID:    userID,
		TenantID:  tenantID,
		Resource:  path,
		Action:    method,
		Status:    status,
		IPAddress: ipAddress,
		UserAgent: userAgent,
		RequestID: requestID,
		Duration:  duration,
		Details: map[string]interface{}{
			"status_code": statusCode,
		},
	}

	a.LogEvent(event)
}

// LogBlobOperation logs a blob operation
func (a *AuditLogger) LogBlobOperation(tenantID, userID, operation, hash, ipAddress, requestID string, success bool, size int64) {
	status := "success"
	if !success {
		status = "error"
	}

	event := &AuditEvent{
		Timestamp: time.Now(),
		EventType: "blob_operation",
		UserID:    userID,
		TenantID:  tenantID,
		Resource:  hash,
		Action:    operation,
		Status:    status,
		IPAddress: ipAddress,
		RequestID: requestID,
		Details: map[string]interface{}{
			"blob_hash": hash,
			"size":      size,
		},
	}

	a.LogEvent(event)
}

// LogAuthEvent logs an authentication event
func (a *AuditLogger) LogAuthEvent(tenantID, userID, action, ipAddress, userAgent string, success bool) {
	status := "success"
	if !success {
		status = "failure"
	}

	event := &AuditEvent{
		Timestamp: time.Now(),
		EventType: "auth_event",
		UserID:    userID,
		TenantID:  tenantID,
		Action:    action,
		Status:    status,
		IPAddress: ipAddress,
		UserAgent: userAgent,
	}

	a.LogEvent(event)
}

// LogAdminOperation logs an administrative operation
func (a *AuditLogger) LogAdminOperation(userID, operation, resource, ipAddress string, details map[string]interface{}) {
	event := &AuditEvent{
		Timestamp: time.Now(),
		EventType: "admin_operation",
		UserID:    userID,
		Resource:  resource,
		Action:    operation,
		Status:    "success",
		IPAddress: ipAddress,
		Details:   details,
	}

	a.LogEvent(event)
}

// rotateLog rotates the audit log file
func (a *AuditLogger) rotateLog() {
	if a.file == nil {
		return
	}

	// Close current file
	a.file.Close()

	// Rename current file with timestamp
	timestamp := time.Now().Format("2006-01-02_15-04-05")
	backupFile := fmt.Sprintf("%s.%s.backup", a.logFile, timestamp)

	if err := os.Rename(a.logFile, backupFile); err != nil {
		a.logger.Errorf("Failed to rotate audit log: %v", err)
		return
	}

	// Open new file
	var err error
	a.file, err = os.OpenFile(a.logFile, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		a.logger.Errorf("Failed to create new audit log file: %v", err)
		return
	}

	a.logger.SetOutput(a.file)
	a.logger.Infof("Audit log rotated to %s", backupFile)
}

// Close closes the audit logger
func (a *AuditLogger) Close() error {
	a.mutex.Lock()
	defer a.mutex.Unlock()

	if a.file != nil {
		return a.file.Close()
	}
	return nil
}

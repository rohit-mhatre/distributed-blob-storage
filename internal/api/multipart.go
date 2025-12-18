package api

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sync"
	"time"
)

// MultipartUpload represents a multipart upload session
type MultipartUpload struct {
	UploadID    string            `json:"uploadId"`
	TenantID    string            `json:"tenantId"`
	ContentType string            `json:"contentType"`
	Parts       map[int]*PartInfo `json:"parts"` // partNumber -> PartInfo
	CreatedAt   time.Time         `json:"createdAt"`
	ExpiresAt   time.Time         `json:"expiresAt"`
}

// PartInfo represents information about an uploaded part
type PartInfo struct {
	PartNumber int    `json:"partNumber"`
	ETag       string `json:"etag"` // Hash of the part
	Size       int64  `json:"size"`
	UploadedAt time.Time `json:"uploadedAt"`
}

// MultipartManager manages multipart uploads
type MultipartManager struct {
	uploads map[string]*MultipartUpload // uploadID -> MultipartUpload
	mutex   sync.RWMutex
}

var (
	// Global multipart manager instance
	MultipartManagerInstance = &MultipartManager{
		uploads: make(map[string]*MultipartUpload),
	}
)

// CreateMultipartUpload creates a new multipart upload session
func (m *MultipartManager) CreateMultipartUpload(tenantID, contentType string) (string, error) {
	uploadID := generateUploadID()
	
	m.mutex.Lock()
	defer m.mutex.Unlock()

	upload := &MultipartUpload{
		UploadID:    uploadID,
		TenantID:    tenantID,
		ContentType: contentType,
		Parts:       make(map[int]*PartInfo),
		CreatedAt:   time.Now(),
		ExpiresAt:   time.Now().Add(24 * time.Hour), // Expires in 24 hours
	}

	m.uploads[uploadID] = upload
	return uploadID, nil
}

// GetMultipartUpload retrieves a multipart upload session
func (m *MultipartManager) GetMultipartUpload(uploadID string) (*MultipartUpload, error) {
	m.mutex.RLock()
	defer m.mutex.RUnlock()

	upload, ok := m.uploads[uploadID]
	if !ok {
		return nil, fmt.Errorf("multipart upload not found: %s", uploadID)
	}

	// Check if expired
	if time.Now().After(upload.ExpiresAt) {
		return nil, fmt.Errorf("multipart upload expired: %s", uploadID)
	}

	return upload, nil
}

// UploadPart uploads a part of a multipart upload
func (m *MultipartManager) UploadPart(uploadID string, partNumber int, data io.Reader) (*PartInfo, error) {
	upload, err := m.GetMultipartUpload(uploadID)
	if err != nil {
		return nil, err
	}

	// Read part data
	partData, err := io.ReadAll(data)
	if err != nil {
		return nil, fmt.Errorf("failed to read part data: %w", err)
	}

	// Calculate hash (ETag) for the part
	hash := sha256.Sum256(partData)
	etag := hex.EncodeToString(hash[:])

	partInfo := &PartInfo{
		PartNumber: partNumber,
		ETag:       etag,
		Size:       int64(len(partData)),
		UploadedAt: time.Now(),
	}

	// Store part info
	m.mutex.Lock()
	upload.Parts[partNumber] = partInfo
	m.mutex.Unlock()

	return partInfo, nil
}

// CompleteMultipartUpload completes a multipart upload by combining all parts
func (m *MultipartManager) CompleteMultipartUpload(uploadID string, partETags map[int]string) (*CompleteMultipartResult, error) {
	upload, err := m.GetMultipartUpload(uploadID)
	if err != nil {
		return nil, err
	}

	// Verify all parts are present
	for partNum, expectedETag := range partETags {
		part, ok := upload.Parts[partNum]
		if !ok {
			return nil, fmt.Errorf("part %d not found", partNum)
		}
		if part.ETag != expectedETag {
			return nil, fmt.Errorf("part %d ETag mismatch: expected %s, got %s", partNum, expectedETag, part.ETag)
		}
	}

	// Create result
	result := &CompleteMultipartResult{
		UploadID: uploadID,
		Parts:    make([]PartInfo, 0, len(upload.Parts)),
	}

	// Collect parts in order
	for i := 1; i <= len(upload.Parts); i++ {
		if part, ok := upload.Parts[i]; ok {
			result.Parts = append(result.Parts, *part)
		}
	}

	// Calculate final hash (concatenate all parts and hash)
	// Note: In a real implementation, you'd read the parts from storage and combine them
	combinedHash := calculateCombinedHash(result.Parts)

	result.FinalETag = combinedHash
	result.Size = calculateTotalSize(result.Parts)

	// Remove upload from active uploads
	m.mutex.Lock()
	delete(m.uploads, uploadID)
	m.mutex.Unlock()

	return result, nil
}

// AbortMultipartUpload aborts a multipart upload
func (m *MultipartManager) AbortMultipartUpload(uploadID string) error {
	m.mutex.Lock()
	defer m.mutex.Unlock()

	if _, ok := m.uploads[uploadID]; !ok {
		return fmt.Errorf("multipart upload not found: %s", uploadID)
	}

	delete(m.uploads, uploadID)
	return nil
}

// CompleteMultipartResult contains the result of completing a multipart upload
type CompleteMultipartResult struct {
	UploadID  string     `json:"uploadId"`
	FinalETag string     `json:"etag"`
	Size      int64      `json:"size"`
	Parts     []PartInfo `json:"parts"`
}

// Helper functions

func generateUploadID() string {
	// Generate a unique upload ID (simplified - use UUID in production)
	hash := sha256.Sum256([]byte(fmt.Sprintf("%d", time.Now().UnixNano())))
	return hex.EncodeToString(hash[:16]) // Use first 32 characters
}

func calculateCombinedHash(parts []PartInfo) string {
	// In a real implementation, you'd combine the part hashes
	// For now, we'll create a hash of all part ETags concatenated
	combined := ""
	for _, part := range parts {
		combined += part.ETag
	}
	hash := sha256.Sum256([]byte(combined))
	return hex.EncodeToString(hash[:])
}

func calculateTotalSize(parts []PartInfo) int64 {
	var total int64
	for _, part := range parts {
		total += part.Size
	}
	return total
}


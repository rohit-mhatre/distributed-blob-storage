package storage

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

type StorageEngine struct {
	basePath string
}

func NewStorageEngine(basePath string) (*StorageEngine, error) {
	if err := os.MkdirAll(basePath, 0755); err != nil {
		return nil, err
	}

	return &StorageEngine{
		basePath: basePath,
	}, nil
}

// Store saves data and returns content hash (SHA-256)
func (s *StorageEngine) Store(data io.Reader) (string, error) {
	// Calculate hash while reading
	hash := sha256.New()
	tee := io.TeeReader(data, hash)

	// Create temp file
	tempFile, err := os.CreateTemp(s.basePath, "temp-*")
	if err != nil {
		return "", err
	}
	defer tempFile.Close()

	// Write data to temp file
	if _, err := io.Copy(tempFile, tee); err != nil {
		os.Remove(tempFile.Name())
		return "", err
	}

	// Get final hash
	hashBytes := hash.Sum(nil)
	hashStr := hex.EncodeToString(hashBytes)

	// Move to final location based on hash
	finalPath := s.getPath(hashStr)
	if err := os.MkdirAll(filepath.Dir(finalPath), 0755); err != nil {
		os.Remove(tempFile.Name())
		return "", err
	}

	// Rename temp file to final name
	if err := os.Rename(tempFile.Name(), finalPath); err != nil {
		os.Remove(tempFile.Name())
		return "", err
	}

	return hashStr, nil
}

// StoreWithHash stores data with a pre-computed hash (for encrypted storage)
func (s *StorageEngine) StoreWithHash(hashStr string, data io.Reader) (string, error) {
	// Create temp file
	tempFile, err := os.CreateTemp(s.basePath, "temp-*")
	if err != nil {
		return "", err
	}
	defer tempFile.Close()

	// Write data to temp file
	if _, err := io.Copy(tempFile, data); err != nil {
		os.Remove(tempFile.Name())
		return "", err
	}

	// Move to final location based on provided hash
	finalPath := s.getPath(hashStr)
	if err := os.MkdirAll(filepath.Dir(finalPath), 0755); err != nil {
		os.Remove(tempFile.Name())
		return "", err
	}

	// Rename temp file to final name
	if err := os.Rename(tempFile.Name(), finalPath); err != nil {
		os.Remove(tempFile.Name())
		return "", err
	}

	return hashStr, nil
}

// Retrieve gets data by content hash
func (s *StorageEngine) Retrieve(hash string) (io.ReadCloser, error) {
	path := s.getPath(hash)

	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("blob not found: %w", err)
	}

	return file, nil
}

// Delete removes blob by hash
func (s *StorageEngine) Delete(hash string) error {
	path := s.getPath(hash)
	return os.Remove(path)
}

// Exists checks if blob exists
func (s *StorageEngine) Exists(hash string) bool {
	path := s.getPath(hash)
	_, err := os.Stat(path)
	return err == nil
}

// getPath generates filesystem path from hash
// Uses first 2 chars as subdirectory for better distribution
// Example: abc123... -> /storage/ab/c1/abc123...
func (s *StorageEngine) getPath(hash string) string {
	if len(hash) < 4 {
		return filepath.Join(s.basePath, hash)
	}

	return filepath.Join(
		s.basePath,
		hash[0:2],  // First directory level
		hash[2:4],  // Second directory level
		hash,       // Full hash as filename
	)
}

// Size returns blob size in bytes
func (s *StorageEngine) Size(hash string) (int64, error) {
	path := s.getPath(hash)
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

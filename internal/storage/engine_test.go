package storage_test

import (
	"bytes"
	"io"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/rohit-mhatre/blob-storage/internal/storage"
)

func TestStorageEngine_Store(t *testing.T) {
	// Create temp directory
	tmpDir, err := os.MkdirTemp("", "blob-storage-test")
	assert.NoError(t, err)
	defer os.RemoveAll(tmpDir)

	// Initialize engine
	engine, err := storage.NewStorageEngine(tmpDir)
	assert.NoError(t, err)

	// Store blob
	data := []byte("hello world")
	hash, err := engine.Store(bytes.NewReader(data))
	assert.NoError(t, err)
	assert.NotEmpty(t, hash)

	// Verify stored
	assert.True(t, engine.Exists(hash))
}

func TestStorageEngine_Retrieve(t *testing.T) {
	tmpDir, _ := os.MkdirTemp("", "blob-storage-test")
	defer os.RemoveAll(tmpDir)

	engine, _ := storage.NewStorageEngine(tmpDir)

	// Store
	original := []byte("test data")
	hash, _ := engine.Store(bytes.NewReader(original))

	// Retrieve
	reader, err := engine.Retrieve(hash)
	assert.NoError(t, err)
	defer reader.Close()

	retrieved, _ := io.ReadAll(reader)
	assert.Equal(t, original, retrieved)
}

func TestStorageEngine_Size(t *testing.T) {
	tmpDir, _ := os.MkdirTemp("", "blob-storage-test")
	defer os.RemoveAll(tmpDir)

	engine, _ := storage.NewStorageEngine(tmpDir)

	data := []byte("hello world")
	hash, _ := engine.Store(bytes.NewReader(data))

	size, err := engine.Size(hash)
	assert.NoError(t, err)
	assert.Equal(t, int64(len(data)), size)
}

func TestStorageEngine_Delete(t *testing.T) {
	tmpDir, _ := os.MkdirTemp("", "blob-storage-test")
	defer os.RemoveAll(tmpDir)

	engine, _ := storage.NewStorageEngine(tmpDir)

	data := []byte("hello world")
	hash, _ := engine.Store(bytes.NewReader(data))

	assert.True(t, engine.Exists(hash))

	err := engine.Delete(hash)
	assert.NoError(t, err)
	assert.False(t, engine.Exists(hash))
}

func TestStorageEngine_ContentAddressable(t *testing.T) {
	tmpDir, _ := os.MkdirTemp("", "blob-storage-test")
	defer os.RemoveAll(tmpDir)

	engine, _ := storage.NewStorageEngine(tmpDir)

	data := []byte("same content")

	// Store same content twice
	hash1, _ := engine.Store(bytes.NewReader(data))
	hash2, _ := engine.Store(bytes.NewReader(data))

	// Should get same hash
	assert.Equal(t, hash1, hash2)

	// Should still exist after second store
	assert.True(t, engine.Exists(hash1))
}

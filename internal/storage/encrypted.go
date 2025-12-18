package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/ioutil"

	"github.com/rohit-mhatre/blob-storage/internal/encryption"
)

// EncryptedStorageEngine wraps a StorageEngine with encryption
type EncryptedStorageEngine struct {
	base    *StorageEngine
	encrypt *encryption.EncryptionEngine
	enabled bool
}

// NewEncryptedStorageEngine creates a new encrypted storage engine
func NewEncryptedStorageEngine(base *StorageEngine, encryptEngine *encryption.EncryptionEngine, enabled bool) *EncryptedStorageEngine {
	return &EncryptedStorageEngine{
		base:    base,
		encrypt: encryptEngine,
		enabled: enabled,
	}
}

// Store saves data with optional encryption and returns content hash (SHA-256 of plaintext)
func (s *EncryptedStorageEngine) Store(ctx context.Context, data io.Reader) (string, []byte, error) {
	// Read all data first (needed for both hash calculation and encryption)
	plainData, err := ioutil.ReadAll(data)
	if err != nil {
		return "", nil, fmt.Errorf("failed to read data: %w", err)
	}

	// Calculate hash on plaintext (content-addressable requirement)
	hash := sha256.Sum256(plainData)
	hashStr := hex.EncodeToString(hash[:])

	var envelopeKey []byte
	var dataToStore io.Reader

	if s.enabled && s.encrypt != nil {
		// Encrypt the data
		encryptedReader, envelope, err := s.encrypt.Encrypt(ctx, bytes.NewReader(plainData))
		if err != nil {
			return "", nil, fmt.Errorf("failed to encrypt data: %w", err)
		}

		// Encode envelope key for storage in metadata
		envelopeKeyBytes, err := encryption.EncodeEnvelopeKeyBase64(envelope)
		if err != nil {
			return "", nil, fmt.Errorf("failed to encode envelope key: %w", err)
		}
		envelopeKey = []byte(envelopeKeyBytes)

		dataToStore = encryptedReader
	} else {
		// No encryption
		dataToStore = bytes.NewReader(plainData)
	}

	// Store the data using the plaintext hash as the filename
	// This maintains content-addressable semantics even with encryption
	storedHash, err := s.base.StoreWithHash(hashStr, dataToStore)
	if err != nil {
		return "", nil, fmt.Errorf("failed to store data: %w", err)
	}

	// Verify the stored hash matches (it should since we use plaintext hash as filename)
	if storedHash != hashStr {
		return "", nil, fmt.Errorf("hash mismatch: expected %s, got %s", hashStr, storedHash)
	}

	return hashStr, envelopeKey, nil
}

// Retrieve retrieves data and decrypts if necessary
func (s *EncryptedStorageEngine) Retrieve(ctx context.Context, hash string, envelopeKey []byte) (io.ReadCloser, error) {
	// First, try to retrieve with the hash as-is (in case it's stored with plain hash)
	reader, err := s.base.Retrieve(hash)
	if err != nil {
		// If not found, it might be stored with encrypted hash
		// In a real implementation, we'd look up the encrypted hash from metadata
		return nil, fmt.Errorf("blob not found: %w", err)
	}

	if !s.enabled || len(envelopeKey) == 0 {
		// No encryption, return as-is
		return reader, nil
	}

	// Decode envelope key
	envelope, err := encryption.DecodeEnvelopeKeyBase64(string(envelopeKey))
	if err != nil {
		reader.Close()
		return nil, fmt.Errorf("failed to decode envelope key: %w", err)
	}

	// Read encrypted data
	encryptedData, err := ioutil.ReadAll(reader)
	reader.Close()
	if err != nil {
		return nil, fmt.Errorf("failed to read encrypted data: %w", err)
	}

	// Decrypt the data
	plainReader, err := s.encrypt.Decrypt(ctx, bytes.NewReader(encryptedData))
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt data: %w", err)
	}

	// Return as ReadCloser
	return io.NopCloser(plainReader), nil
}

// Delete removes blob by hash
func (s *EncryptedStorageEngine) Delete(hash string) error {
	return s.base.Delete(hash)
}

// Exists checks if blob exists
func (s *EncryptedStorageEngine) Exists(hash string) bool {
	return s.base.Exists(hash)
}

// Size returns encrypted blob size in bytes
func (s *EncryptedStorageEngine) Size(hash string) (int64, error) {
	return s.base.Size(hash)
}

// IsEncryptionEnabled returns whether encryption is enabled
func (s *EncryptedStorageEngine) IsEncryptionEnabled() bool {
	return s.enabled && s.encrypt != nil
}

package encryption

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"

	"golang.org/x/crypto/nacl/secretbox"
)

// KMSProvider defines the interface for Key Management Service integration
type KMSProvider interface {
	// GenerateDataKey generates a new data encryption key
	GenerateDataKey(ctx context.Context, keyID string) ([]byte, error)
	
	// DecryptDataKey decrypts an encrypted data key
	DecryptDataKey(ctx context.Context, encryptedKey []byte, keyID string) ([]byte, error)
	
	// EncryptDataKey encrypts a data key (for storage)
	EncryptDataKey(ctx context.Context, plainKey []byte, keyID string) ([]byte, error)
	
	// KeyID returns the current key ID (for rotation)
	KeyID(ctx context.Context) (string, error)
}

// MockKMS is a simple in-memory KMS for development/testing
type MockKMS struct {
	masterKey []byte
	keyID     string
}

// NewMockKMS creates a new mock KMS provider
func NewMockKMS() (*MockKMS, error) {
	masterKey := make([]byte, 32) // 256 bits
	if _, err := rand.Read(masterKey); err != nil {
		return nil, fmt.Errorf("failed to generate master key: %w", err)
	}

	return &MockKMS{
		masterKey: masterKey,
		keyID:     "mock-key-v1",
	}, nil
}

// GenerateDataKey generates a new data encryption key
func (m *MockKMS) GenerateDataKey(ctx context.Context, keyID string) ([]byte, error) {
	dataKey := make([]byte, 32) // 256 bits for AES-256
	if _, err := rand.Read(dataKey); err != nil {
		return nil, fmt.Errorf("failed to generate data key: %w", err)
	}
	return dataKey, nil
}

// DecryptDataKey decrypts an encrypted data key using secretbox
func (m *MockKMS) DecryptDataKey(ctx context.Context, encryptedKey []byte, keyID string) ([]byte, error) {
	if len(encryptedKey) < 32+secretbox.Overhead {
		return nil, fmt.Errorf("invalid encrypted key length")
	}

	var nonce [24]byte
	copy(nonce[:], encryptedKey[:24])

	var key [32]byte
	copy(key[:], m.masterKey)

	plainKey, ok := secretbox.Open(nil, encryptedKey[24:], &nonce, &key)
	if !ok {
		return nil, fmt.Errorf("failed to decrypt data key")
	}

	return plainKey, nil
}

// EncryptDataKey encrypts a data key for storage
func (m *MockKMS) EncryptDataKey(ctx context.Context, plainKey []byte, keyID string) ([]byte, error) {
	var nonce [24]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, fmt.Errorf("failed to generate nonce: %w", err)
	}

	var key [32]byte
	copy(key[:], m.masterKey)

	encrypted := secretbox.Seal(nonce[:], plainKey, &nonce, &key)
	return encrypted, nil
}

// KeyID returns the current key ID
func (m *MockKMS) KeyID(ctx context.Context) (string, error) {
	return m.keyID, nil
}

// SetKeyID sets a new key ID (for testing rotation)
func (m *MockKMS) SetKeyID(keyID string) {
	m.keyID = keyID
}

// EnvelopeKey represents an encrypted data encryption key
type EnvelopeKey struct {
	KeyID       string `json:"key_id"`
	EncryptedKey []byte `json:"encrypted_key"`
	Algorithm   string `json:"algorithm"` // e.g., "AES256-GCM"
}

// EnvelopeEncryption provides envelope encryption functionality
type EnvelopeEncryption struct {
	kms    KMSProvider
	keyID  string
	keyCache map[string][]byte // Cache decrypted keys by key ID
}

// NewEnvelopeEncryption creates a new envelope encryption manager
func NewEnvelopeEncryption(kms KMSProvider) (*EnvelopeEncryption, error) {
	ctx := context.Background()
	keyID, err := kms.KeyID(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get key ID: %w", err)
	}

	return &EnvelopeEncryption{
		kms:     kms,
		keyID:   keyID,
		keyCache: make(map[string][]byte),
	}, nil
}

// GenerateDataKey generates and encrypts a new data key
func (e *EnvelopeEncryption) GenerateDataKey(ctx context.Context) (*EnvelopeKey, []byte, error) {
	// Generate plain data key
	plainKey, err := e.kms.GenerateDataKey(ctx, e.keyID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate data key: %w", err)
	}

	// Encrypt the data key
	encryptedKey, err := e.kms.EncryptDataKey(ctx, plainKey, e.keyID)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to encrypt data key: %w", err)
	}

	envelope := &EnvelopeKey{
		KeyID:       e.keyID,
		EncryptedKey: encryptedKey,
		Algorithm:   "AES256-GCM",
	}

	// Cache the plain key for reuse
	e.keyCache[e.keyID] = plainKey

	return envelope, plainKey, nil
}

// DecryptDataKey decrypts an envelope key
func (e *EnvelopeEncryption) DecryptDataKey(ctx context.Context, envelope *EnvelopeKey) ([]byte, error) {
	// Check cache first
	if cached, ok := e.keyCache[envelope.KeyID]; ok {
		return cached, nil
	}

	// Decrypt the data key
	plainKey, err := e.kms.DecryptDataKey(ctx, envelope.EncryptedKey, envelope.KeyID)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt data key: %w", err)
	}

	// Cache the plain key
	e.keyCache[envelope.KeyID] = plainKey

	return plainKey, nil
}

// GetOrCreateDataKey gets an existing data key or creates a new one
func (e *EnvelopeEncryption) GetOrCreateDataKey(ctx context.Context, existingEnvelope *EnvelopeKey) ([]byte, *EnvelopeKey, error) {
	if existingEnvelope != nil && existingEnvelope.KeyID != "" {
		// Decrypt existing key
		plainKey, err := e.DecryptDataKey(ctx, existingEnvelope)
		if err == nil {
			return plainKey, existingEnvelope, nil
		}
		// If decryption fails, generate new key
	}

	// Generate new key
	envelope, plainKey, err := e.GenerateDataKey(ctx)
	if err != nil {
		return nil, nil, err
	}

	return plainKey, envelope, nil
}

// RotateKey rotates to a new master key
func (e *EnvelopeEncryption) RotateKey(ctx context.Context) error {
	newKeyID, err := e.kms.KeyID(ctx)
	if err != nil {
		return fmt.Errorf("failed to get new key ID: %w", err)
	}

	// Clear cache when rotating
	delete(e.keyCache, e.keyID)
	e.keyID = newKeyID

	return nil
}

package encryption

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/ioutil"
)

// EncryptedBlob represents an encrypted blob with metadata
type EncryptedBlob struct {
	EnvelopeKey *EnvelopeKey `json:"envelope_key"`
	Nonce       []byte       `json:"nonce"`
	Data        []byte       `json:"data"`
	Algorithm   string       `json:"algorithm"`
}

// EncryptionEngine provides AES-256-GCM encryption/decryption
type EncryptionEngine struct {
	envelope *EnvelopeEncryption
}

// NewEncryptionEngine creates a new encryption engine
func NewEncryptionEngine(envelope *EnvelopeEncryption) *EncryptionEngine {
	return &EncryptionEngine{
		envelope: envelope,
	}
}

// Encrypt encrypts data using AES-256-GCM
func (e *EncryptionEngine) Encrypt(ctx context.Context, plaintext io.Reader) (io.Reader, *EnvelopeKey, error) {
	// Read all plaintext data
	plainData, err := ioutil.ReadAll(plaintext)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read plaintext: %w", err)
	}

	// Generate new data key
	envelope, dataKey, err := e.envelope.GenerateDataKey(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate data key: %w", err)
	}

	// Create AES cipher
	block, err := aes.NewCipher(dataKey)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create cipher: %w", err)
	}

	// Create GCM mode
	aesGCM, err := cipher.NewGCM(block)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to create GCM: %w", err)
	}

	// Generate nonce
	nonce := make([]byte, aesGCM.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, nil, fmt.Errorf("failed to generate nonce: %w", err)
	}

	// Encrypt data
	ciphertext := aesGCM.Seal(nil, nonce, plainData, nil)

	// Create encrypted blob
	encryptedBlob := &EncryptedBlob{
		EnvelopeKey: envelope,
		Nonce:       nonce,
		Data:        ciphertext,
		Algorithm:   "AES256-GCM",
	}

	// Serialize encrypted blob
	jsonData, err := json.Marshal(encryptedBlob)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to marshal encrypted blob: %w", err)
	}

	return bytes.NewReader(jsonData), envelope, nil
}

// Decrypt decrypts data using AES-256-GCM
func (e *EncryptionEngine) Decrypt(ctx context.Context, ciphertext io.Reader) (io.Reader, error) {
	// Read encrypted blob JSON
	jsonData, err := ioutil.ReadAll(ciphertext)
	if err != nil {
		return nil, fmt.Errorf("failed to read ciphertext: %w", err)
	}

	// Unmarshal encrypted blob
	var encryptedBlob EncryptedBlob
	if err := json.Unmarshal(jsonData, &encryptedBlob); err != nil {
		return nil, fmt.Errorf("failed to unmarshal encrypted blob: %w", err)
	}

	// Validate algorithm
	if encryptedBlob.Algorithm != "AES256-GCM" {
		return nil, fmt.Errorf("unsupported algorithm: %s", encryptedBlob.Algorithm)
	}

	// Decrypt envelope key
	dataKey, err := e.envelope.DecryptDataKey(ctx, encryptedBlob.EnvelopeKey)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt data key: %w", err)
	}

	// Create AES cipher
	block, err := aes.NewCipher(dataKey)
	if err != nil {
		return nil, fmt.Errorf("failed to create cipher: %w", err)
	}

	// Create GCM mode
	aesGCM, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("failed to create GCM: %w", err)
	}

	// Validate nonce size
	if len(encryptedBlob.Nonce) != aesGCM.NonceSize() {
		return nil, fmt.Errorf("invalid nonce size: expected %d, got %d", aesGCM.NonceSize(), len(encryptedBlob.Nonce))
	}

	// Decrypt data
	plaintext, err := aesGCM.Open(nil, encryptedBlob.Nonce, encryptedBlob.Data, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to decrypt data: %w", err)
	}

	return bytes.NewReader(plaintext), nil
}

// EncryptStream encrypts data from a reader and writes to a writer
func (e *EncryptionEngine) EncryptStream(ctx context.Context, plaintext io.Reader, ciphertext io.Writer) (*EnvelopeKey, error) {
	// For streaming, we need to read all data first (GCM requires full data)
	// In production, you might use CTR mode for true streaming
	plainData, err := ioutil.ReadAll(plaintext)
	if err != nil {
		return nil, fmt.Errorf("failed to read plaintext: %w", err)
	}

	reader, envelope, err := e.Encrypt(ctx, bytes.NewReader(plainData))
	if err != nil {
		return nil, err
	}

	_, err = io.Copy(ciphertext, reader)
	return envelope, err
}

// DecryptStream decrypts data from a reader and writes to a writer
func (e *EncryptionEngine) DecryptStream(ctx context.Context, ciphertext io.Reader, plaintext io.Writer) error {
	reader, err := e.Decrypt(ctx, ciphertext)
	if err != nil {
		return err
	}

	_, err = io.Copy(plaintext, reader)
	return err
}

// IsEncrypted checks if data is encrypted by examining the format
func IsEncrypted(data []byte) bool {
	var blob EncryptedBlob
	err := json.Unmarshal(data, &blob)
	if err != nil {
		return false
	}
	return blob.Algorithm == "AES256-GCM" && blob.EnvelopeKey != nil && len(blob.Nonce) > 0
}

// GetEnvelopeKeyFromEncrypted extracts the envelope key from encrypted data
func GetEnvelopeKeyFromEncrypted(data []byte) (*EnvelopeKey, error) {
	var blob EncryptedBlob
	if err := json.Unmarshal(data, &blob); err != nil {
		return nil, fmt.Errorf("failed to unmarshal encrypted blob: %w", err)
	}
	return blob.EnvelopeKey, nil
}

// EncodeEnvelopeKeyBase64 encodes envelope key for storage in metadata
func EncodeEnvelopeKeyBase64(envelope *EnvelopeKey) (string, error) {
	data, err := json.Marshal(envelope)
	if err != nil {
		return "", fmt.Errorf("failed to marshal envelope key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

// DecodeEnvelopeKeyBase64 decodes envelope key from metadata
func DecodeEnvelopeKeyBase64(encoded string) (*EnvelopeKey, error) {
	data, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("failed to decode envelope key: %w", err)
	}

	var envelope EnvelopeKey
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("failed to unmarshal envelope key: %w", err)
	}

	return &envelope, nil
}

package encryption

import (
	"bytes"
	"context"
	"io"
	"io/ioutil"
	"testing"
)

func TestEncryptionEngine_EncryptDecrypt(t *testing.T) {
	// Initialize mock KMS
	kms, err := NewMockKMS()
	if err != nil {
		t.Fatalf("Failed to create mock KMS: %v", err)
	}

	// Initialize envelope encryption
	envelope, err := NewEnvelopeEncryption(kms)
	if err != nil {
		t.Fatalf("Failed to create envelope encryption: %v", err)
	}

	// Initialize encryption engine
	engine := NewEncryptionEngine(envelope)

	ctx := context.Background()
	plaintext := []byte("Hello, World! This is a test message for encryption.")

	// Encrypt
	encryptedReader, envelope, err := engine.Encrypt(ctx, bytes.NewReader(plaintext))
	if err != nil {
		t.Fatalf("Failed to encrypt: %v", err)
	}

	encryptedData, err := ioutil.ReadAll(encryptedReader)
	if err != nil {
		t.Fatalf("Failed to read encrypted data: %v", err)
	}

	if len(encryptedData) == 0 {
		t.Fatal("Encrypted data is empty")
	}

	// Decrypt
	decryptedReader, err := engine.Decrypt(ctx, bytes.NewReader(encryptedData))
	if err != nil {
		t.Fatalf("Failed to decrypt: %v", err)
	}

	decryptedData, err := ioutil.ReadAll(decryptedReader)
	if err != nil {
		t.Fatalf("Failed to read decrypted data: %v", err)
	}

	// Verify
	if !bytes.Equal(plaintext, decryptedData) {
		t.Errorf("Decrypted data doesn't match plaintext. Expected: %s, Got: %s", string(plaintext), string(decryptedData))
	}
}

func TestEncryptionEngine_Streaming(t *testing.T) {
	// Initialize mock KMS
	kms, err := NewMockKMS()
	if err != nil {
		t.Fatalf("Failed to create mock KMS: %v", err)
	}

	// Initialize envelope encryption
	envelope, err := NewEnvelopeEncryption(kms)
	if err != nil {
		t.Fatalf("Failed to create envelope encryption: %v", err)
	}

	// Initialize encryption engine
	engine := NewEncryptionEngine(envelope)

	ctx := context.Background()
	plaintext := []byte("Test streaming encryption and decryption.")

	// Encrypt stream
	var encryptedBuf bytes.Buffer
	envelope, err = engine.EncryptStream(ctx, bytes.NewReader(plaintext), &encryptedBuf)
	if err != nil {
		t.Fatalf("Failed to encrypt stream: %v", err)
	}

	// Decrypt stream
	var decryptedBuf bytes.Buffer
	err = engine.DecryptStream(ctx, bytes.NewReader(encryptedBuf.Bytes()), &decryptedBuf)
	if err != nil {
		t.Fatalf("Failed to decrypt stream: %v", err)
	}

	// Verify
	if !bytes.Equal(plaintext, decryptedBuf.Bytes()) {
		t.Errorf("Decrypted data doesn't match plaintext. Expected: %s, Got: %s", string(plaintext), string(decryptedBuf.Bytes()))
	}
}

func TestIsEncrypted(t *testing.T) {
	// Initialize mock KMS
	kms, err := NewMockKMS()
	if err != nil {
		t.Fatalf("Failed to create mock KMS: %v", err)
	}

	// Initialize envelope encryption
	envelope, err := NewEnvelopeEncryption(kms)
	if err != nil {
		t.Fatalf("Failed to create envelope encryption: %v", err)
	}

	// Initialize encryption engine
	engine := NewEncryptionEngine(envelope)

	ctx := context.Background()
	plaintext := []byte("Test IsEncrypted function.")

	// Encrypt
	encryptedReader, _, err := engine.Encrypt(ctx, bytes.NewReader(plaintext))
	if err != nil {
		t.Fatalf("Failed to encrypt: %v", err)
	}

	encryptedData, err := ioutil.ReadAll(encryptedReader)
	if err != nil {
		t.Fatalf("Failed to read encrypted data: %v", err)
	}

	// Test IsEncrypted
	if !IsEncrypted(encryptedData) {
		t.Error("IsEncrypted returned false for encrypted data")
	}

	// Test with plaintext
	if IsEncrypted(plaintext) {
		t.Error("IsEncrypted returned true for plaintext data")
	}
}


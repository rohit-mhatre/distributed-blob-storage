package types

import "time"

type BlobMetadata struct {
	Hash         string            `json:"hash"`
	Size         int64             `json:"size"`
	ContentType  string            `json:"contentType"`
	TenantID     string            `json:"tenantId"`
	Checksums    map[string]string `json:"checksums"`
	Tags         map[string]string `json:"tags"`
	Tier         string            `json:"tier"`
	CreatedAt    time.Time         `json:"createdAt"`
	ExpiresAt    *time.Time        `json:"expiresAt,omitempty"`
	EnvelopeKey  string            `json:"envelopeKey,omitempty"` // Base64-encoded envelope key for encryption
	Encrypted    bool              `json:"encrypted,omitempty"`   // Whether blob is encrypted at rest
}

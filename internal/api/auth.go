package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/sirupsen/logrus"
)

// TenantIDKey is the context key for tenant ID
type TenantIDKey struct{}

// AuthMiddleware provides API key-based authentication
type AuthMiddleware struct {
	apiKeys map[string]string // apiKey -> tenantID
	mutex   sync.RWMutex
	logger  *logrus.Logger
}

// NewAuthMiddleware creates a new authentication middleware
func NewAuthMiddleware(logger *logrus.Logger) *AuthMiddleware {
	return &AuthMiddleware{
		apiKeys: make(map[string]string),
		logger:  logger,
	}
}

// AddAPIKey adds an API key for a tenant
func (a *AuthMiddleware) AddAPIKey(apiKey, tenantID string) {
	a.mutex.Lock()
	defer a.mutex.Unlock()
	a.apiKeys[apiKey] = tenantID
	a.logger.Infof("Added API key for tenant: %s", tenantID)
}

// GenerateAPIKey generates a random API key
func (a *AuthMiddleware) GenerateAPIKey() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return hex.EncodeToString(bytes), nil
}

// Middleware returns the authentication middleware function
func (a *AuthMiddleware) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Extract API key from Authorization header
		authHeader := r.Header.Get("Authorization")
		if authHeader == "" {
			a.logger.Warnf("Missing Authorization header from %s", r.RemoteAddr)
			http.Error(w, "Missing Authorization header", http.StatusUnauthorized)
			return
		}

		// Expected format: "Bearer <api-key>"
		parts := strings.SplitN(authHeader, " ", 2)
		if len(parts) != 2 || parts[0] != "Bearer" {
			a.logger.Warnf("Invalid Authorization header format from %s", r.RemoteAddr)
			http.Error(w, "Invalid Authorization header format. Expected: Bearer <api-key>", http.StatusUnauthorized)
			return
		}

		apiKey := parts[1]

		// Validate API key
		a.mutex.RLock()
		tenantID, exists := a.apiKeys[apiKey]
		a.mutex.RUnlock()

		if !exists {
			a.logger.Warnf("Invalid API key from %s", r.RemoteAddr)
			http.Error(w, "Invalid API key", http.StatusUnauthorized)
			return
		}

		// Add tenant ID to request context
		ctx := context.WithValue(r.Context(), TenantIDKey{}, tenantID)
		r = r.WithContext(ctx)

		a.logger.Debugf("Authenticated request for tenant %s from %s", tenantID, r.RemoteAddr)
		next.ServeHTTP(w, r)
	})
}

// GetTenantID extracts tenant ID from request context
func GetTenantID(ctx context.Context) (string, error) {
	tenantID, ok := ctx.Value(TenantIDKey{}).(string)
	if !ok {
		return "", fmt.Errorf("tenant ID not found in context")
	}
	return tenantID, nil
}

// SetupDefaultAPIKeys sets up some default API keys for development
func (a *AuthMiddleware) SetupDefaultAPIKeys() error {
	// Default tenant for development
	defaultAPIKey := "dev-api-key-12345"
	a.AddAPIKey(defaultAPIKey, "default-tenant")

	// Generate a few more for testing
	for i := 1; i <= 3; i++ {
		apiKey, err := a.GenerateAPIKey()
		if err != nil {
			return fmt.Errorf("failed to generate API key: %w", err)
		}
		tenantID := fmt.Sprintf("tenant-%d", i)
		a.AddAPIKey(apiKey, tenantID)
	}

	a.logger.Info("Default API keys configured for development")
	return nil
}

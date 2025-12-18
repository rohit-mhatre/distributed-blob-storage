package observability

import (
	"crypto/tls"
	"fmt"
	"net/http"
	"time"

	"github.com/sirupsen/logrus"
)

// SecurityConfig holds security-related configuration
type SecurityConfig struct {
	TLSEnabled      bool
	CertFile        string
	KeyFile         string
	MinTLSVersion   uint16
	CipherSuites    []uint16
	AuditEnabled    bool
	AuditLogFile    string
	AuditMaxSize    int64
	RateLimitEnabled bool
	RateLimitRPM    int
}

// TLSConfig creates a TLS configuration
func CreateTLSConfig(config SecurityConfig) (*tls.Config, error) {
	if !config.TLSEnabled {
		return nil, nil
	}

	tlsConfig := &tls.Config{
		MinVersion: config.MinTLSVersion,
		CipherSuites: config.CipherSuites,
	}

	if config.CertFile != "" && config.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(config.CertFile, config.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("failed to load TLS certificates: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}

	// Set secure defaults
	if tlsConfig.MinVersion == 0 {
		tlsConfig.MinVersion = tls.VersionTLS12
	}

	if len(tlsConfig.CipherSuites) == 0 {
		tlsConfig.CipherSuites = []uint16{
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305,
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
		}
	}

	tlsConfig.PreferServerCipherSuites = true
	tlsConfig.SessionTicketsDisabled = false

	return tlsConfig, nil
}

// SecurityMiddleware provides security-related HTTP middleware
type SecurityMiddleware struct {
	auditLogger   *AuditLogger
	rateLimiter   *RateLimiter
	corsEnabled   bool
	corsOrigins   []string
	logger        *logrus.Logger
}

// NewSecurityMiddleware creates a new security middleware
func NewSecurityMiddleware(config SecurityConfig, logger *logrus.Logger) (*SecurityMiddleware, error) {
	var auditLogger *AuditLogger
	var err error

	if config.AuditEnabled {
		auditLogger, err = NewAuditLogger(config.AuditLogFile, config.AuditMaxSize, config.AuditEnabled)
		if err != nil {
			return nil, fmt.Errorf("failed to create audit logger: %w", err)
		}
	}

	var rateLimiter *RateLimiter
	if config.RateLimitEnabled {
		rateLimiter = NewRateLimiter(config.RateLimitRPM)
	}

	return &SecurityMiddleware{
		auditLogger: auditLogger,
		rateLimiter: rateLimiter,
		corsEnabled: true, // Enable CORS by default
		corsOrigins: []string{"*"}, // Allow all origins for development
		logger:      logger,
	}, nil
}

// Middleware returns the security middleware
func (s *SecurityMiddleware) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Rate limiting
		if s.rateLimiter != nil {
			allowed := s.rateLimiter.Allow(r.RemoteAddr)
			if !allowed {
				s.logger.Warnf("Rate limit exceeded for %s", r.RemoteAddr)
				http.Error(w, "Rate limit exceeded", http.StatusTooManyRequests)
				return
			}
		}

		// CORS headers
		if s.corsEnabled {
			for _, origin := range s.corsOrigins {
				if origin == "*" || origin == r.Header.Get("Origin") {
					w.Header().Set("Access-Control-Allow-Origin", origin)
					break
				}
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, HEAD, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Requested-With")
			w.Header().Set("Access-Control-Max-Age", "86400")
		}

		// Handle preflight requests
		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}

		// Security headers
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("X-XSS-Protection", "1; mode=block")
		w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")

		// Extract tenant ID for audit logging
		tenantID := "unknown"
		if tenant, ok := r.Context().Value("tenant_id").(string); ok {
			tenantID = tenant
		}

		// Audit logging
		if s.auditLogger != nil {
			start := time.Now()
			defer func() {
				duration := time.Since(start)
				// Note: In a real implementation, you'd capture the response status
				// This is simplified for the example
				s.auditLogger.LogAPIRequest(
					tenantID,
					"api_user", // Would come from auth context
					r.Method,
					r.URL.Path,
					r.RemoteAddr,
					r.Header.Get("User-Agent"),
					r.Header.Get("X-Request-ID"), // Correlation ID
					200, // Would be captured from response
					duration,
				)
			}()
		}

		next.ServeHTTP(w, r)
	})
}

// GetAuditLogger returns the audit logger
func (s *SecurityMiddleware) GetAuditLogger() *AuditLogger {
	return s.auditLogger
}

// Close closes the security middleware and its resources
func (s *SecurityMiddleware) Close() error {
	if s.auditLogger != nil {
		return s.auditLogger.Close()
	}
	return nil
}

// RateLimiter provides simple rate limiting
type RateLimiter struct {
	requests map[string][]time.Time
	rpm      int
}

// NewRateLimiter creates a new rate limiter
func NewRateLimiter(rpm int) *RateLimiter {
	return &RateLimiter{
		requests: make(map[string][]time.Time),
		rpm:      rpm,
	}
}

// Allow checks if a request is allowed
func (r *RateLimiter) Allow(key string) bool {
	now := time.Now()
	window := now.Add(-time.Minute)

	// Clean old entries
	if requests, exists := r.requests[key]; exists {
		valid := make([]time.Time, 0)
		for _, req := range requests {
			if req.After(window) {
				valid = append(valid, req)
			}
		}
		r.requests[key] = valid
	}

	// Check if under limit
	if len(r.requests[key]) >= r.rpm {
		return false
	}

	// Add current request
	r.requests[key] = append(r.requests[key], now)
	return true
}

// GenerateSelfSignedCert generates a self-signed certificate for development
func GenerateSelfSignedCert() (certPEM, keyPEM []byte, err error) {
	// This would generate a self-signed certificate for development
	// Implementation omitted for brevity - would use crypto/rsa and crypto/x509
	return nil, nil, fmt.Errorf("self-signed certificate generation not implemented")
}

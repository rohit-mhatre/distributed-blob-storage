package api

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"github.com/sirupsen/logrus"
	"github.com/rohit-mhatre/blob-storage/internal/hash"
	"github.com/rohit-mhatre/blob-storage/internal/metadata"
	"github.com/rohit-mhatre/blob-storage/internal/quota"
	"github.com/rohit-mhatre/blob-storage/internal/replication"
	"github.com/rohit-mhatre/blob-storage/internal/storage"
	"github.com/rohit-mhatre/blob-storage/pkg/types"
)

type Server struct {
	router         *mux.Router
	storage        *storage.StorageEngine
	encryptedStore *storage.EncryptedStorageEngine
	metadata       metadata.Store
	auth           *AuthMiddleware
	hashRing       *hash.HashRing
	replicationMgr *replication.Manager
	quotaMgr       *quota.Manager
	drainManager   interface{ ShouldAcceptWrites() bool } // Drain manager interface
	logger         *logrus.Logger
}

func NewServer(storage *storage.StorageEngine, encryptedStore *storage.EncryptedStorageEngine, metadata metadata.Store, auth *AuthMiddleware, hashRing *hash.HashRing, replicationMgr *replication.Manager, quotaMgr *quota.Manager, drainManager interface{ ShouldAcceptWrites() bool }, logger *logrus.Logger) *Server {
	s := &Server{
		router:         mux.NewRouter(),
		storage:        storage,
		encryptedStore: encryptedStore,
		metadata:       metadata,
		auth:           auth,
		hashRing:       hashRing,
		replicationMgr: replicationMgr,
		quotaMgr:       quotaMgr,
		drainManager:   drainManager,
		logger:         logger,
	}
	s.setupRoutes()
	return s
}

func (s *Server) setupRoutes() {
	// Create subrouter with authentication
	apiRouter := s.router.PathPrefix("/").Subrouter()
	apiRouter.Use(s.auth.Middleware)

	// Blob operations (authenticated)
	apiRouter.HandleFunc("/blobs", s.handleUpload).Methods("POST")
	apiRouter.HandleFunc("/blobs/{hash}", s.handleDownload).Methods("GET")
	apiRouter.HandleFunc("/blobs/{hash}", s.handleDelete).Methods("DELETE")
	apiRouter.HandleFunc("/blobs/{hash}/exists", s.handleExists).Methods("HEAD")
	apiRouter.HandleFunc("/blobs/{hash}/info", s.handleInfo).Methods("GET")

	// Tenant operations
	apiRouter.HandleFunc("/tenant/blobs", s.handleListTenantBlobs).Methods("GET")
	apiRouter.HandleFunc("/tenant/quota", s.handleGetQuota).Methods("GET")

	// Multipart upload operations
	apiRouter.HandleFunc("/multipart/upload", s.handleCreateMultipartUpload).Methods("POST")
	apiRouter.HandleFunc("/multipart/upload/{uploadId}/part/{partNumber:[0-9]+}", s.handleUploadPart).Methods("PUT")
	apiRouter.HandleFunc("/multipart/upload/{uploadId}/complete", s.handleCompleteMultipartUpload).Methods("POST")
	apiRouter.HandleFunc("/multipart/upload/{uploadId}", s.handleAbortMultipartUpload).Methods("DELETE")

	// Hash ring operations
	apiRouter.HandleFunc("/ring/status", s.handleRingStatus).Methods("GET")
	apiRouter.HandleFunc("/ring/distribution", s.handleRingDistribution).Methods("GET")

	// Replication operations
	apiRouter.HandleFunc("/replication/status", s.handleReplicationStatus).Methods("GET")

	// Health check (no auth required)
	s.router.HandleFunc("/health", s.handleHealth).Methods("GET")

	// Internal replication endpoint (mTLS protected, no API key auth)
	s.router.HandleFunc("/internal/replicate/{hash}", s.handleReplicate).Methods("PUT")

	// Global middleware
	s.router.Use(s.loggingMiddleware)
	s.router.Use(s.corsMiddleware)
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	// Limit request size (100 MB default)
	r.Body = http.MaxBytesReader(w, r.Body, 100*1024*1024)

	// Check if node is draining (reject new writes during drain)
	if s.drainManager != nil && !s.drainManager.ShouldAcceptWrites() {
		s.logger.Warnf("Rejecting upload for tenant %s: node is draining", tenantID)
		http.Error(w, "Node is draining, writes not accepted", http.StatusServiceUnavailable)
		return
	}

	// Read body data and calculate hash
	bodyData, err := io.ReadAll(r.Body)
	if err != nil {
		s.logger.Errorf("Failed to read request body: %v", err)
		http.Error(w, "Failed to read request", http.StatusBadRequest)
		return
	}

	// Check quota before storing
	if s.quotaMgr != nil {
		requestedSize := int64(len(bodyData))
		if err := s.quotaMgr.CheckQuota(r.Context(), tenantID, requestedSize); err != nil {
			if quotaErr, ok := err.(*quota.QuotaExceededError); ok {
				s.logger.Warnf("Quota exceeded for tenant %s: %v", tenantID, quotaErr)
				w.Header().Set("X-Quota-Usage", fmt.Sprintf("%d", quotaErr.Usage))
				w.Header().Set("X-Quota-Limit", fmt.Sprintf("%d", quotaErr.Quota))
				http.Error(w, "Quota exceeded", http.StatusPayloadTooLarge)
				return
			}
			s.logger.Errorf("Failed to check quota for tenant %s: %v", tenantID, err)
			// Continue anyway if quota check fails (don't block uploads)
		}
	}

	// Store with encryption if enabled
	var hashStr string
	var envelopeKey []byte
	var size int64

	if s.encryptedStore != nil && s.encryptedStore.IsEncryptionEnabled() {
		// Use encrypted storage
		hashStr, envelopeKey, err = s.encryptedStore.Store(r.Context(), bytes.NewReader(bodyData))
		if err != nil {
			s.logger.Errorf("Encrypted upload failed for tenant %s: %v", tenantID, err)
			http.Error(w, "Upload failed", http.StatusInternalServerError)
			return
		}

		// Get blob size
		size, err = s.encryptedStore.Size(hashStr)
		if err != nil {
			s.logger.Errorf("Failed to get blob size for %s: %v", hashStr, err)
			size = 0 // Continue anyway
		}
	} else {
		// Calculate hash
		hash := sha256.Sum256(bodyData)
		hashStr = hex.EncodeToString(hash[:])

		// Use replication manager to store with quorum
		if s.replicationMgr != nil {
			err = s.replicationMgr.Store(r.Context(), hashStr, bytes.NewReader(bodyData))
			if err != nil {
				s.logger.Errorf("Replication failed for tenant %s: %v", tenantID, err)
				http.Error(w, "Upload failed", http.StatusInternalServerError)
				return
			}
		} else {
			// Fallback to direct storage (for single-node mode)
			_, err := s.storage.Store(bytes.NewReader(bodyData))
			if err != nil {
				s.logger.Errorf("Upload failed for tenant %s: %v", tenantID, err)
				http.Error(w, "Upload failed", http.StatusInternalServerError)
				return
			}
		}

		// Get blob size
		size, err = s.storage.Size(hashStr)
		if err != nil {
			s.logger.Errorf("Failed to get blob size for %s: %v", hashStr, err)
			size = 0 // Continue anyway
		}
	}

	// Create metadata
	meta := &types.BlobMetadata{
		Hash:        hashStr,
		Size:        size,
		ContentType: r.Header.Get("Content-Type"),
		TenantID:    tenantID,
		CreatedAt:   time.Now(),
		Encrypted:   s.encryptedStore != nil && s.encryptedStore.IsEncryptionEnabled(),
		EnvelopeKey: string(envelopeKey),
	}

	// Extract tags from headers (optional)
	if tagsHeader := r.Header.Get("X-Blob-Tags"); tagsHeader != "" {
		meta.Tags = parseTags(tagsHeader)
	}

	// Store metadata
	if err := s.metadata.Put(r.Context(), meta); err != nil {
		s.logger.Errorf("Failed to store metadata for %s: %v", hashStr, err)
		// Continue anyway - blob is stored, metadata can be reconstructed
	}

	// Update quota usage after successful storage
	if s.quotaMgr != nil {
		s.quotaMgr.UpdateUsage(tenantID, size)
	}

	// Return response
	response := map[string]interface{}{
		"hash": hashStr,
		"url":  "/blobs/" + hashStr,
		"size": size,
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(response)

	s.logger.Infof("Stored blob %s for tenant %s (size: %d bytes)", hashStr, tenantID, size)
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	vars := mux.Vars(r)
	hash := vars["hash"]

	// Verify tenant ownership via metadata
	meta, err := s.metadata.Get(r.Context(), hash)
	if err != nil {
		http.Error(w, "Blob not found", http.StatusNotFound)
		return
	}

	if meta.TenantID != tenantID {
		s.logger.Warnf("Tenant %s attempted to download blob %s owned by %s", tenantID, hash, meta.TenantID)
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	// Open blob with encryption if enabled
	var reader io.ReadCloser
	var size int64
	var err error

	if s.encryptedStore != nil && s.encryptedStore.IsEncryptionEnabled() && meta.Encrypted {
		// Use encrypted storage
		envelopeKey := []byte(meta.EnvelopeKey)
		reader, err = s.encryptedStore.Retrieve(r.Context(), hash, envelopeKey)
		if err != nil {
			s.logger.Errorf("Encrypted retrieve failed: %v", err)
			http.Error(w, "Retrieve failed", http.StatusInternalServerError)
			return
		}
		defer reader.Close()

		// Get size from metadata (encrypted size may differ)
		size = meta.Size
	} else {
		// Check if blob exists in storage
		if !s.storage.Exists(hash) {
			http.Error(w, "Blob not found", http.StatusNotFound)
			return
		}

		// Open blob
		reader, err = s.storage.Retrieve(hash)
		if err != nil {
			s.logger.Errorf("Retrieve failed: %v", err)
			http.Error(w, "Retrieve failed", http.StatusInternalServerError)
			return
		}
		defer reader.Close()

		// Get size for Content-Length header
		size, _ = s.storage.Size(hash)
	}

	// Check for Range header
	rangeHeader := r.Header.Get("Range")
	if rangeHeader != "" {
		// Parse range request
		ranges, err := ParseRangeHeader(rangeHeader, size)
		if err != nil {
			// Invalid range - return 416 Range Not Satisfiable
			w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			s.logger.Debugf("Invalid range request for blob %s: %v", hash, err)
			return
		}

		// Support single range for now (multiple ranges would require multipart/byteranges)
		if len(ranges) > 0 {
			reqRange := ranges[0]

			// Validate range
			if err := ValidateRange(reqRange, size); err != nil {
				w.Header().Set("Content-Range", fmt.Sprintf("bytes */%d", size))
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				s.logger.Debugf("Invalid range for blob %s: %v", hash, err)
				return
			}

			// Try to seek if reader supports it
			seeker, ok := reader.(io.Seeker)
			if ok {
				_, err := seeker.Seek(reqRange.Start, io.SeekStart)
				if err != nil {
					s.logger.Errorf("Failed to seek to position %d: %v", reqRange.Start, err)
					http.Error(w, "Failed to seek", http.StatusInternalServerError)
					return
				}
			} else {
				// Reader doesn't support seeking - need to skip bytes
				_, err := io.CopyN(io.Discard, reader, reqRange.Start)
				if err != nil {
					s.logger.Errorf("Failed to skip to position %d: %v", reqRange.Start, err)
					http.Error(w, "Failed to skip", http.StatusInternalServerError)
					return
				}
			}

			// Calculate range length
			rangeLength := reqRange.End - reqRange.Start + 1

			// Set headers for partial content
			contentType := "application/octet-stream"
			if meta.ContentType != "" {
				contentType = meta.ContentType
			}

			w.Header().Set("Content-Type", contentType)
			w.Header().Set("Content-Range", FormatContentRange(reqRange.Start, reqRange.End, size))
			w.Header().Set("Content-Length", fmt.Sprintf("%d", rangeLength))
			w.Header().Set("Accept-Ranges", "bytes")
			w.WriteHeader(http.StatusPartialContent)

			// Stream only the requested range
			_, err = io.CopyN(w, reader, rangeLength)
			if err != nil {
				s.logger.Errorf("Failed to stream range for blob %s: %v", hash, err)
				return
			}

			s.logger.Debugf("Downloaded range %d-%d of blob %s for tenant %s", reqRange.Start, reqRange.End, hash, tenantID)
			return
		}
	}

	// No range request - serve full blob
	contentType := "application/octet-stream"
	if meta.ContentType != "" {
		contentType = meta.ContentType
	}

	// Stream to client
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", fmt.Sprintf("%d", size))
	w.Header().Set("Accept-Ranges", "bytes")
	w.WriteHeader(http.StatusOK)

	io.Copy(w, reader)
	s.logger.Debugf("Downloaded blob %s for tenant %s", hash, tenantID)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	vars := mux.Vars(r)
	hash := vars["hash"]

	// Get metadata before deleting (for quota update and tenant verification)
	var blobSize int64
	meta, err := s.metadata.Get(r.Context(), hash)
	if err == nil {
		if meta.TenantID != tenantID {
			s.logger.Warnf("Tenant %s attempted to delete blob %s owned by %s", tenantID, hash, meta.TenantID)
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		blobSize = meta.Size
	}

	// Delete from storage
	if err := s.storage.Delete(hash); err != nil {
		http.Error(w, "Delete failed", http.StatusInternalServerError)
		return
	}

	// Delete metadata
	if err := s.metadata.Delete(r.Context(), hash); err != nil {
		s.logger.Warnf("Failed to delete metadata for %s: %v", hash, err)
		// Continue anyway - blob is deleted
	}

	// Update quota usage after successful deletion
	if s.quotaMgr != nil && blobSize > 0 {
		s.quotaMgr.UpdateUsage(tenantID, -blobSize)
	}

	w.WriteHeader(http.StatusNoContent)
	s.logger.Infof("Deleted blob %s for tenant %s", hash, tenantID)
}

func (s *Server) handleExists(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	vars := mux.Vars(r)
	hash := vars["hash"]

	// Check metadata for tenant ownership
	meta, err := s.metadata.Get(r.Context(), hash)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	if meta.TenantID != tenantID {
		w.WriteHeader(http.StatusNotFound) // Don't reveal existence to other tenants
		return
	}

	if s.storage.Exists(hash) {
		w.WriteHeader(http.StatusOK)
	} else {
		w.WriteHeader(http.StatusNotFound)
	}
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	vars := mux.Vars(r)
	hash := vars["hash"]

	// Get metadata
	meta, err := s.metadata.Get(r.Context(), hash)
	if err != nil {
		// Fallback to basic info if metadata not found
		if !s.storage.Exists(hash) {
			http.Error(w, "Blob not found", http.StatusNotFound)
			return
		}

		size, _ := s.storage.Size(hash)
		info := map[string]interface{}{
			"hash": hash,
			"size": size,
			"note": "metadata not available",
		}

		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(info)
		return
	}

	// Verify tenant ownership
	if meta.TenantID != tenantID {
		s.logger.Warnf("Tenant %s attempted to access blob %s owned by %s", tenantID, hash, meta.TenantID)
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(meta)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	status := map[string]interface{}{
		"status": "healthy",
	}

	// Add drain status if drain manager is available
	if s.drainManager != nil {
		if !s.drainManager.ShouldAcceptWrites() {
			status["draining"] = true
			status["acceptsWrites"] = false
		} else {
			status["draining"] = false
			status["acceptsWrites"] = true
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(status)
}

// Middleware: Logging
func (s *Server) loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.logger.Infof("%s %s from %s", r.Method, r.URL.Path, r.RemoteAddr)
		next.ServeHTTP(w, r)
	})
}

// Middleware: CORS
func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, HEAD")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")

		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleListTenantBlobs(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	// Parse limit query parameter
	limit := 50 // default
	if limitStr := r.URL.Query().Get("limit"); limitStr != "" {
		if l, err := strconv.Atoi(limitStr); err == nil && l > 0 && l <= 1000 {
			limit = l
		}
	}

	// List tenant blobs
	blobs, err := s.metadata.ListByTenant(r.Context(), tenantID, limit)
	if err != nil {
		s.logger.Errorf("Failed to list blobs for tenant %s: %v", tenantID, err)
		http.Error(w, "Failed to list blobs", http.StatusInternalServerError)
		return
	}

	response := map[string]interface{}{
		"tenant": tenantID,
		"count":  len(blobs),
		"limit":  limit,
		"blobs":  blobs,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)

	s.logger.Debugf("Listed %d blobs for tenant %s", len(blobs), tenantID)
}

func (s *Server) handleGetQuota(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	if s.quotaMgr == nil {
		http.Error(w, "Quota management not enabled", http.StatusServiceUnavailable)
		return
	}

	// Get quota information
	quotaInfo, err := s.quotaMgr.GetQuotaInfo(r.Context(), tenantID)
	if err != nil {
		s.logger.Errorf("Failed to get quota info for tenant %s: %v", tenantID, err)
		http.Error(w, "Failed to get quota information", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(quotaInfo)

	s.logger.Debugf("Retrieved quota info for tenant %s", tenantID)
}

func (s *Server) handleRingStatus(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	status := map[string]interface{}{
		"tenant":          tenantID,
		"nodeCount":       s.hashRing.NodeCount(),
		"virtualNodes":    s.hashRing.VirtualNodeCount(),
		"nodes":           s.hashRing.Nodes(),
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(status)
}

func (s *Server) handleRingDistribution(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	// Parse query parameters
	keysParam := r.URL.Query().Get("keys")
	count := 10 // default
	if countStr := r.URL.Query().Get("count"); countStr != "" {
		if c, err := strconv.Atoi(countStr); err == nil && c > 0 && c <= 1000 {
			count = c
		}
	}

	var keys []string
	if keysParam != "" {
		// Use provided keys
		keys = strings.Split(keysParam, ",")
		for i := range keys {
			keys[i] = strings.TrimSpace(keys[i])
		}
	} else {
		// Generate sample keys
		for i := 0; i < count; i++ {
			keys = append(keys, fmt.Sprintf("sample-key-%d", i))
		}
	}

	// Calculate distribution
	distribution := make(map[string][]string)
	for _, key := range keys {
		node := s.hashRing.GetNode(key)
		distribution[node] = append(distribution[node], key)
	}

	result := map[string]interface{}{
		"tenant":       tenantID,
		"totalKeys":    len(keys),
		"nodeCount":    s.hashRing.NodeCount(),
		"distribution": distribution,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(result)
}

func (s *Server) handleReplicationStatus(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	status := map[string]interface{}{
		"tenant":            tenantID,
		"replicationFactor": s.hashRing.NodeCount(), // Simplified - in real cluster this would be different
		"nodeID":            "node1", // Simplified - should come from config
		"replicationEnabled": s.replicationMgr != nil,
	}

	if s.replicationMgr != nil {
		// Add more detailed status if replication is enabled
		status["quorumWrites"] = 2 // From config
		status["quorumReads"] = 2  // From config
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(status)
}

func (s *Server) handleReplicate(w http.ResponseWriter, r *http.Request) {
	// Internal endpoint for replication - expects mTLS, no API key auth
	vars := mux.Vars(r)
	hash := vars["hash"]

	// Limit request size (100 MB default)
	r.Body = http.MaxBytesReader(w, r.Body, 100*1024*1024)

	// Read body data
	bodyData, err := io.ReadAll(r.Body)
	if err != nil {
		s.logger.Errorf("Failed to read replication body: %v", err)
		http.Error(w, "Failed to read request", http.StatusBadRequest)
		return
	}

	// Store the replicated blob
	if s.encryptedStore != nil && s.encryptedStore.IsEncryptionEnabled() {
		// For encrypted storage, we need to handle encrypted blobs
		// For now, store as-is (encrypted data is already encrypted)
		_, err = s.storage.StoreWithHash(hash, bytes.NewReader(bodyData))
	} else {
		// Store with the provided hash (replicated blob)
		_, err = s.storage.StoreWithHash(hash, bytes.NewReader(bodyData))
	}

	if err != nil {
		s.logger.Errorf("Replication store failed for %s: %v", hash, err)
		http.Error(w, "Replication failed", http.StatusInternalServerError)
		return
	}

	s.logger.Debugf("Replicated blob %s (size: %d bytes)", hash, len(bodyData))
	w.WriteHeader(http.StatusOK)
}

func (s *Server) handleCreateMultipartUpload(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	contentType := r.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	// Create multipart upload
	uploadID, err := MultipartManagerInstance.CreateMultipartUpload(tenantID, contentType)
	if err != nil {
		s.logger.Errorf("Failed to create multipart upload for tenant %s: %v", tenantID, err)
		http.Error(w, "Failed to create multipart upload", http.StatusInternalServerError)
		return
	}

	response := map[string]interface{}{
		"uploadId": uploadID,
		"tenantId": tenantID,
		"contentType": contentType,
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(response)

	s.logger.Infof("Created multipart upload %s for tenant %s", uploadID, tenantID)
}

func (s *Server) handleUploadPart(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	vars := mux.Vars(r)
	uploadID := vars["uploadId"]
	partNumber, err := strconv.Atoi(vars["partNumber"])
	if err != nil {
		http.Error(w, "Invalid part number", http.StatusBadRequest)
		return
	}

	// Verify upload belongs to tenant
	upload, err := MultipartManagerInstance.GetMultipartUpload(uploadID)
	if err != nil {
		s.logger.Errorf("Failed to get multipart upload %s: %v", uploadID, err)
		http.Error(w, "Multipart upload not found", http.StatusNotFound)
		return
	}

	if upload.TenantID != tenantID {
		s.logger.Warnf("Tenant %s attempted to upload part to upload %s owned by %s", tenantID, uploadID, upload.TenantID)
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	// Limit request size (100 MB per part)
	r.Body = http.MaxBytesReader(w, r.Body, 100*1024*1024)

	// Upload part
	partInfo, err := MultipartManagerInstance.UploadPart(uploadID, partNumber, r.Body)
	if err != nil {
		s.logger.Errorf("Failed to upload part %d for upload %s: %v", partNumber, uploadID, err)
		http.Error(w, "Failed to upload part", http.StatusInternalServerError)
		return
	}

	response := map[string]interface{}{
		"uploadId":   uploadID,
		"partNumber": partInfo.PartNumber,
		"etag":       partInfo.ETag,
		"size":       partInfo.Size,
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", partInfo.ETag)
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(response)

	s.logger.Debugf("Uploaded part %d for upload %s (size: %d bytes)", partNumber, uploadID, partInfo.Size)
}

func (s *Server) handleCompleteMultipartUpload(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	vars := mux.Vars(r)
	uploadID := vars["uploadId"]

	// Verify upload belongs to tenant
	upload, err := MultipartManagerInstance.GetMultipartUpload(uploadID)
	if err != nil {
		s.logger.Errorf("Failed to get multipart upload %s: %v", uploadID, err)
		http.Error(w, "Multipart upload not found", http.StatusNotFound)
		return
	}

	if upload.TenantID != tenantID {
		s.logger.Warnf("Tenant %s attempted to complete upload %s owned by %s", tenantID, uploadID, upload.TenantID)
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	// Parse completion request (list of part ETags)
	var completionRequest struct {
		Parts []struct {
			PartNumber int    `json:"partNumber"`
			ETag       string `json:"etag"`
		} `json:"parts"`
	}

	if err := json.NewDecoder(r.Body).Decode(&completionRequest); err != nil {
		http.Error(w, "Invalid request body", http.StatusBadRequest)
		return
	}

	// Build part ETags map
	partETags := make(map[int]string)
	for _, part := range completionRequest.Parts {
		partETags[part.PartNumber] = part.ETag
	}

	// Complete multipart upload
	result, err := MultipartManagerInstance.CompleteMultipartUpload(uploadID, partETags)
	if err != nil {
		s.logger.Errorf("Failed to complete multipart upload %s: %v", uploadID, err)
		http.Error(w, fmt.Sprintf("Failed to complete multipart upload: %v", err), http.StatusBadRequest)
		return
	}

	// Now we need to store the combined blob
	// In a real implementation, you'd read all parts from storage, combine them, and store
	// For now, we'll create metadata entry (parts are already stored individually)
	
	// Create final blob metadata
	meta := &types.BlobMetadata{
		Hash:        result.FinalETag,
		Size:        result.Size,
		ContentType: upload.ContentType,
		TenantID:    tenantID,
		CreatedAt:   time.Now(),
	}

	// Store metadata
	if err := s.metadata.Put(r.Context(), meta); err != nil {
		s.logger.Errorf("Failed to store metadata for completed multipart upload %s: %v", uploadID, err)
		// Continue anyway - parts are stored
	}

	// Update quota usage
	if s.quotaMgr != nil {
		s.quotaMgr.UpdateUsage(tenantID, result.Size)
	}

	response := map[string]interface{}{
		"uploadId": result.UploadID,
		"hash":     result.FinalETag,
		"etag":     result.FinalETag,
		"size":     result.Size,
		"url":      "/blobs/" + result.FinalETag,
	}

	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("ETag", result.FinalETag)
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(response)

	s.logger.Infof("Completed multipart upload %s for tenant %s (hash: %s, size: %d)", uploadID, tenantID, result.FinalETag, result.Size)
}

func (s *Server) handleAbortMultipartUpload(w http.ResponseWriter, r *http.Request) {
	// Get tenant ID from context
	tenantID, err := GetTenantID(r.Context())
	if err != nil {
		s.logger.Errorf("Failed to get tenant ID: %v", err)
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}

	vars := mux.Vars(r)
	uploadID := vars["uploadId"]

	// Verify upload belongs to tenant
	upload, err := MultipartManagerInstance.GetMultipartUpload(uploadID)
	if err != nil {
		s.logger.Errorf("Failed to get multipart upload %s: %v", uploadID, err)
		http.Error(w, "Multipart upload not found", http.StatusNotFound)
		return
	}

	if upload.TenantID != tenantID {
		s.logger.Warnf("Tenant %s attempted to abort upload %s owned by %s", tenantID, uploadID, upload.TenantID)
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}

	// Abort multipart upload
	if err := MultipartManagerInstance.AbortMultipartUpload(uploadID); err != nil {
		s.logger.Errorf("Failed to abort multipart upload %s: %v", uploadID, err)
		http.Error(w, "Failed to abort multipart upload", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
	s.logger.Infof("Aborted multipart upload %s for tenant %s", uploadID, tenantID)
}

// parseTags parses comma-separated key=value pairs from header
func parseTags(tagsStr string) map[string]string {
	tags := make(map[string]string)
	pairs := strings.Split(tagsStr, ",")

	for _, pair := range pairs {
		parts := strings.SplitN(strings.TrimSpace(pair), "=", 2)
		if len(parts) == 2 {
			tags[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
		}
	}

	return tags
}

func (s *Server) Router() *mux.Router {
	return s.router
}

func (s *Server) Start(addr string) error {
	s.logger.Infof("Starting server on %s", addr)
	return http.ListenAndServe(addr, s.router)
}

// StartTLS starts the server with TLS support
func (s *Server) StartTLS(addr string, tlsConfig *tls.Config) error {
	s.logger.Infof("Starting server with TLS on %s", addr)
	server := &http.Server{
		Addr:      addr,
		Handler:   s.router,
		TLSConfig: tlsConfig,
	}
	return server.ListenAndServeTLS("", "") // Cert/key are in TLSConfig
}

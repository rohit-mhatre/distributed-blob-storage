package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gorilla/mux"
	"github.com/rohit-mhatre/blob-storage/internal/hash"
	"github.com/rohit-mhatre/blob-storage/internal/node"
	"github.com/sirupsen/logrus"
)

type AdminAPI struct {
	membership    *node.Membership
	hashRing      *hash.HashRing
	backupManager interface{} // We'll define this interface
	drainManager  *node.DrainManager
	logger        *logrus.Logger
}

// BackupManager interface for admin operations
type BackupManager interface {
	CreateBackup(ctx context.Context) (string, error)
	ListBackups() ([]string, error)
	GetBackupInfo(backupName string) (map[string]interface{}, error)
}

func NewAdminAPI(membership *node.Membership, hashRing *hash.HashRing, backupManager interface{}, drainManager *node.DrainManager, logger *logrus.Logger) *AdminAPI {
	return &AdminAPI{
		membership:    membership,
		hashRing:      hashRing,
		backupManager: backupManager,
		drainManager:  drainManager,
		logger:        logger,
	}
}

func (a *AdminAPI) SetupRoutes(router *mux.Router) {
	// Admin routes - these should be protected in production
	adminRouter := router.PathPrefix("/admin").Subrouter()

	// Cluster management
	adminRouter.HandleFunc("/members", a.handleListMembers).Methods("GET")
	adminRouter.HandleFunc("/cluster/status", a.handleClusterStatus).Methods("GET")

	// Hash ring management
	adminRouter.HandleFunc("/ring/status", a.handleRingStatus).Methods("GET")
	adminRouter.HandleFunc("/ring/nodes", a.handleRingNodes).Methods("GET")

	// Node management
	adminRouter.HandleFunc("/nodes/{nodeID}", a.handleNodeInfo).Methods("GET")

	// System operations
	adminRouter.HandleFunc("/health/detailed", a.handleDetailedHealth).Methods("GET")

	// Backup operations
	adminRouter.HandleFunc("/backup", a.handleCreateBackup).Methods("POST")
	adminRouter.HandleFunc("/backup", a.handleListBackups).Methods("GET")
	adminRouter.HandleFunc("/backup/{backupName}", a.handleGetBackupInfo).Methods("GET")

	// Drain operations
	adminRouter.HandleFunc("/drain/start", a.handleStartDrain).Methods("POST")
	adminRouter.HandleFunc("/drain/stop", a.handleStopDrain).Methods("POST")
	adminRouter.HandleFunc("/drain/complete", a.handleCompleteDrain).Methods("POST")
	adminRouter.HandleFunc("/drain/status", a.handleDrainStatus).Methods("GET")
}

func (a *AdminAPI) handleListMembers(w http.ResponseWriter, r *http.Request) {
	members := a.membership.Members()

	memberInfo := make([]map[string]interface{}, len(members))
	for i, member := range members {
		memberInfo[i] = map[string]interface{}{
			"name":   member.Name,
			"addr":   member.Addr.String(),
			"port":   member.Port,
			"state":  member.State.String(),
			"alive":  member.State == 1, // memberlist.StateAlive = 1
		}
	}

	response := map[string]interface{}{
		"members": memberInfo,
		"count":   len(members),
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

func (a *AdminAPI) handleClusterStatus(w http.ResponseWriter, r *http.Request) {
	members := a.membership.Members()

	aliveCount := 0
	suspectCount := 0
	deadCount := 0
	leavingCount := 0

	for _, member := range members {
		switch member.State {
		case 1: // StateAlive
			aliveCount++
		case 2: // StateSuspect
			suspectCount++
		case 3: // StateDead
			deadCount++
		case 4: // StateLeft
			leavingCount++
		}
	}

	status := map[string]interface{}{
		"clusterSize":   len(members),
		"aliveNodes":    aliveCount,
		"suspectNodes":  suspectCount,
		"deadNodes":     deadCount,
		"leavingNodes":  leavingCount,
		"isHealthy":     a.membership.IsHealthy(),
		"nodeID":        "current-node", // Should be injected
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(status)
}

func (a *AdminAPI) handleRingStatus(w http.ResponseWriter, r *http.Request) {
	status := map[string]interface{}{
		"nodeCount":       a.hashRing.NodeCount(),
		"virtualNodes":    a.hashRing.VirtualNodeCount(),
		"nodes":           a.hashRing.Nodes(),
		"averageLoad":     float64(a.hashRing.VirtualNodeCount()) / float64(max(1, a.hashRing.NodeCount())),
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(status)
}

func (a *AdminAPI) handleRingNodes(w http.ResponseWriter, r *http.Request) {
	nodes := a.hashRing.Nodes()

	nodeDetails := make([]map[string]interface{}, len(nodes))
	for i, nodeID := range nodes {
		nodeDetails[i] = map[string]interface{}{
			"id":            nodeID,
			"virtualNodes":  150, // This should be configurable
			"load":          float64(a.hashRing.VirtualNodeCount()) / float64(len(nodes)),
		}
	}

	response := map[string]interface{}{
		"nodes": nodeDetails,
		"total": len(nodes),
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

func (a *AdminAPI) handleNodeInfo(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	nodeID := vars["nodeID"]

	member := a.membership.GetMember(nodeID)
	if member == nil {
		http.Error(w, "Node not found", http.StatusNotFound)
		return
	}

	nodeInfo := map[string]interface{}{
		"id":     member.Name,
		"addr":   member.Addr.String(),
		"port":   member.Port,
		"state":  member.State.String(),
		"alive":  member.State == 1,
		"meta":   string(member.Meta),
	}

	// Add hash ring information if this node exists in ring
	nodes := a.hashRing.Nodes()
	for _, ringNode := range nodes {
		if ringNode == nodeID {
			nodeInfo["inRing"] = true
			break
		}
	}
	if nodeInfo["inRing"] == nil {
		nodeInfo["inRing"] = false
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(nodeInfo)
}

func (a *AdminAPI) handleDetailedHealth(w http.ResponseWriter, r *http.Request) {
	members := a.membership.Members()

	health := map[string]interface{}{
		"status":           "healthy",
		"clusterSize":      len(members),
		"hashRingNodes":    a.hashRing.NodeCount(),
		"virtualNodes":     a.hashRing.VirtualNodeCount(),
		"isHealthy":        a.membership.IsHealthy(),
		"timestamp":        "current-time", // Should be current timestamp
	}

	// Check for any issues
	issues := []string{}

	if !a.membership.IsHealthy() {
		health["status"] = "unhealthy"
		issues = append(issues, "cluster is not healthy")
	}

	if a.hashRing.NodeCount() == 0 {
		health["status"] = "unhealthy"
		issues = append(issues, "no nodes in hash ring")
	}

	if len(members) != a.hashRing.NodeCount() {
		issues = append(issues, "memberlist and hash ring node counts don't match")
	}

	health["issues"] = issues

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(health)
}

func (a *AdminAPI) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	if a.backupManager == nil {
		http.Error(w, "Backup manager not configured", http.StatusServiceUnavailable)
		return
	}

	backupName, err := a.backupManager.CreateBackup(r.Context())
	if err != nil {
		a.logger.Errorf("Failed to create backup: %v", err)
		http.Error(w, fmt.Sprintf("Failed to create backup: %v", err), http.StatusInternalServerError)
		return
	}

	response := map[string]interface{}{
		"backup_name": backupName,
		"status":      "success",
		"timestamp":   time.Now(),
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(response)
}

func (a *AdminAPI) handleListBackups(w http.ResponseWriter, r *http.Request) {
	if a.backupManager == nil {
		http.Error(w, "Backup manager not configured", http.StatusServiceUnavailable)
		return
	}

	backups, err := a.backupManager.ListBackups()
	if err != nil {
		a.logger.Errorf("Failed to list backups: %v", err)
		http.Error(w, fmt.Sprintf("Failed to list backups: %v", err), http.StatusInternalServerError)
		return
	}

	response := map[string]interface{}{
		"backups": backups,
		"count":   len(backups),
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}

func (a *AdminAPI) handleGetBackupInfo(w http.ResponseWriter, r *http.Request) {
	if a.backupManager == nil {
		http.Error(w, "Backup manager not configured", http.StatusServiceUnavailable)
		return
	}

	vars := mux.Vars(r)
	backupName := vars["backupName"]

	info, err := a.backupManager.GetBackupInfo(backupName)
	if err != nil {
		a.logger.Errorf("Failed to get backup info for %s: %v", backupName, err)
		http.Error(w, fmt.Sprintf("Backup not found: %s", backupName), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(info)
}

func (a *AdminAPI) handleStartDrain(w http.ResponseWriter, r *http.Request) {
	if a.drainManager == nil {
		http.Error(w, "Drain manager not configured", http.StatusServiceUnavailable)
		return
	}

	var request struct {
		GracePeriod string `json:"gracePeriod"` // e.g., "5m", "10s"
	}

	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		// Default grace period if not specified
		request.GracePeriod = "5m"
	}

	gracePeriod := 5 * time.Minute // Default
	if request.GracePeriod != "" {
		var err error
		gracePeriod, err = time.ParseDuration(request.GracePeriod)
		if err != nil {
			http.Error(w, fmt.Sprintf("Invalid grace period: %v", err), http.StatusBadRequest)
			return
		}
	}

	if err := a.drainManager.StartDraining(gracePeriod); err != nil {
		a.logger.Errorf("Failed to start drain: %v", err)
		http.Error(w, fmt.Sprintf("Failed to start drain: %v", err), http.StatusBadRequest)
		return
	}

	status := a.drainManager.GetDrainStatus()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(status)

	a.logger.Infof("Started draining node with grace period %v", gracePeriod)
}

func (a *AdminAPI) handleStopDrain(w http.ResponseWriter, r *http.Request) {
	if a.drainManager == nil {
		http.Error(w, "Drain manager not configured", http.StatusServiceUnavailable)
		return
	}

	if err := a.drainManager.StopDraining(); err != nil {
		a.logger.Errorf("Failed to stop drain: %v", err)
		http.Error(w, fmt.Sprintf("Failed to stop drain: %v", err), http.StatusBadRequest)
		return
	}

	status := a.drainManager.GetDrainStatus()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(status)

	a.logger.Infof("Stopped draining node")
}

func (a *AdminAPI) handleCompleteDrain(w http.ResponseWriter, r *http.Request) {
	if a.drainManager == nil {
		http.Error(w, "Drain manager not configured", http.StatusServiceUnavailable)
		return
	}

	if err := a.drainManager.CompleteDrain(); err != nil {
		a.logger.Errorf("Failed to complete drain: %v", err)
		http.Error(w, fmt.Sprintf("Failed to complete drain: %v", err), http.StatusBadRequest)
		return
	}

	status := a.drainManager.GetDrainStatus()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(status)

	a.logger.Infof("Completed draining node")
}

func (a *AdminAPI) handleDrainStatus(w http.ResponseWriter, r *http.Request) {
	if a.drainManager == nil {
		http.Error(w, "Drain manager not configured", http.StatusServiceUnavailable)
		return
	}

	status := a.drainManager.GetDrainStatus()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(status)
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

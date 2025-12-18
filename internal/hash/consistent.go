package hash

import (
	"crypto/md5"
	"fmt"
	"sort"
	"sync"
)

type HashRing struct {
	mu           sync.RWMutex
	nodes        map[string]bool          // node ID -> active
	ring         []uint32                 // sorted hash values
	ringMap      map[uint32]string        // hash -> node ID
	virtualNodes int                      // virtual nodes per physical node
}

func NewHashRing(virtualNodes int) *HashRing {
	return &HashRing{
		nodes:        make(map[string]bool),
		ring:         make([]uint32, 0),
		ringMap:      make(map[uint32]string),
		virtualNodes: virtualNodes,
	}
}

// AddNode adds a physical node with virtual nodes
func (h *HashRing) AddNode(nodeID string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.nodes[nodeID] {
		return // Already exists
	}

	h.nodes[nodeID] = true

	// Add virtual nodes
	for i := 0; i < h.virtualNodes; i++ {
		vNodeKey := fmt.Sprintf("%s:%d", nodeID, i)
		hash := h.hashKey(vNodeKey)

		h.ring = append(h.ring, hash)
		h.ringMap[hash] = nodeID
	}

	// Sort ring
	sort.Slice(h.ring, func(i, j int) bool {
		return h.ring[i] < h.ring[j]
	})
}

// RemoveNode removes a node and its virtual nodes
func (h *HashRing) RemoveNode(nodeID string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if !h.nodes[nodeID] {
		return
	}

	delete(h.nodes, nodeID)

	// Remove virtual nodes
	for i := 0; i < h.virtualNodes; i++ {
		vNodeKey := fmt.Sprintf("%s:%d", nodeID, i)
		hash := h.hashKey(vNodeKey)

		delete(h.ringMap, hash)

		// Remove from ring
		idx := sort.Search(len(h.ring), func(i int) bool {
			return h.ring[i] >= hash
		})
		if idx < len(h.ring) && h.ring[idx] == hash {
			h.ring = append(h.ring[:idx], h.ring[idx+1:]...)
		}
	}
}

// GetNode returns the node responsible for a key
func (h *HashRing) GetNode(key string) string {
	h.mu.RLock()
	defer h.mu.RUnlock()

	if len(h.ring) == 0 {
		return ""
	}

	hash := h.hashKey(key)

	// Binary search for the first node >= hash
	idx := sort.Search(len(h.ring), func(i int) bool {
		return h.ring[i] >= hash
	})

	// Wrap around if at end
	if idx == len(h.ring) {
		idx = 0
	}

	return h.ringMap[h.ring[idx]]
}

// GetNodes returns N nodes for replication
func (h *HashRing) GetNodes(key string, count int) []string {
	h.mu.RLock()
	defer h.mu.RUnlock()

	if len(h.nodes) == 0 || count == 0 {
		return nil
	}

	hash := h.hashKey(key)

	// Find starting position
	idx := sort.Search(len(h.ring), func(i int) bool {
		return h.ring[i] >= hash
	})

	// Collect unique nodes
	seen := make(map[string]bool)
	result := make([]string, 0, count)

	for len(result) < count && len(seen) < len(h.nodes) {
		if idx >= len(h.ring) {
			idx = 0
		}

		nodeID := h.ringMap[h.ring[idx]]
		if !seen[nodeID] {
			seen[nodeID] = true
			result = append(result, nodeID)
		}

		idx++
	}

	return result
}

// hashKey computes MD5 hash of key
func (h *HashRing) hashKey(key string) uint32 {
	hash := md5.Sum([]byte(key))
	return uint32(hash[0])<<24 | uint32(hash[1])<<16 | uint32(hash[2])<<8 | uint32(hash[3])
}

// Nodes returns all active nodes
func (h *HashRing) Nodes() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()

	nodes := make([]string, 0, len(h.nodes))
	for node := range h.nodes {
		nodes = append(nodes, node)
	}
	return nodes
}

// NodeCount returns the number of active nodes
func (h *HashRing) NodeCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.nodes)
}

// HasNode checks if a node exists
func (h *HashRing) HasNode(nodeID string) bool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.nodes[nodeID]
}

// VirtualNodeCount returns the total number of virtual nodes
func (h *HashRing) VirtualNodeCount() int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return len(h.ring)
}

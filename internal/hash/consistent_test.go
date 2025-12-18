package hash_test

import (
	"fmt"
	"testing"

	"github.com/rohit-mhatre/blob-storage/internal/hash"
	"github.com/stretchr/testify/assert"
)

func TestHashRing_AddNode(t *testing.T) {
	ring := hash.NewHashRing(10) // 10 virtual nodes per physical node

	// Initially empty
	assert.Equal(t, 0, ring.NodeCount())
	assert.Equal(t, 0, ring.VirtualNodeCount())

	// Add first node
	ring.AddNode("node1")
	assert.Equal(t, 1, ring.NodeCount())
	assert.Equal(t, 10, ring.VirtualNodeCount())
	assert.True(t, ring.HasNode("node1"))

	// Add second node
	ring.AddNode("node2")
	assert.Equal(t, 2, ring.NodeCount())
	assert.Equal(t, 20, ring.VirtualNodeCount())
	assert.True(t, ring.HasNode("node2"))

	// Add duplicate node (should be no-op)
	ring.AddNode("node1")
	assert.Equal(t, 2, ring.NodeCount())
	assert.Equal(t, 20, ring.VirtualNodeCount())
}

func TestHashRing_RemoveNode(t *testing.T) {
	ring := hash.NewHashRing(5)

	ring.AddNode("node1")
	ring.AddNode("node2")
	assert.Equal(t, 2, ring.NodeCount())
	assert.Equal(t, 10, ring.VirtualNodeCount())

	// Remove existing node
	ring.RemoveNode("node1")
	assert.Equal(t, 1, ring.NodeCount())
	assert.Equal(t, 5, ring.VirtualNodeCount())
	assert.False(t, ring.HasNode("node1"))
	assert.True(t, ring.HasNode("node2"))

	// Remove non-existing node (should be no-op)
	ring.RemoveNode("node3")
	assert.Equal(t, 1, ring.NodeCount())
	assert.Equal(t, 5, ring.VirtualNodeCount())
}

func TestHashRing_GetNode(t *testing.T) {
	ring := hash.NewHashRing(100) // High virtual node count for better distribution

	// Empty ring
	assert.Equal(t, "", ring.GetNode("any-key"))

	// Single node
	ring.AddNode("node1")
	node := ring.GetNode("test-key")
	assert.Equal(t, "node1", node)

	// Multiple nodes
	ring.AddNode("node2")
	ring.AddNode("node3")

	// Same key should always return same node
	for i := 0; i < 10; i++ {
		assert.Equal(t, ring.GetNode("consistent-key"), ring.GetNode("consistent-key"))
	}

	// Different keys should distribute across nodes
	nodes := make(map[string]int)
	for i := 0; i < 1000; i++ {
		key := fmt.Sprintf("key-%d", i)
		node := ring.GetNode(key)
		nodes[node]++
	}

	// Each node should get some keys
	assert.True(t, len(nodes) >= 2, "Keys should distribute across multiple nodes")
	assert.True(t, nodes["node1"] > 0, "node1 should get some keys")
	assert.True(t, nodes["node2"] > 0, "node2 should get some keys")
	assert.True(t, nodes["node3"] > 0, "node3 should get some keys")
}

func TestHashRing_GetNodes(t *testing.T) {
	ring := hash.NewHashRing(10)

	// Empty ring
	assert.Nil(t, ring.GetNodes("key", 1))

	// Single node
	ring.AddNode("node1")
	nodes := ring.GetNodes("key", 1)
	assert.Equal(t, []string{"node1"}, nodes)

	nodes = ring.GetNodes("key", 3) // Request more than available
	assert.Equal(t, []string{"node1"}, nodes)

	// Multiple nodes
	ring.AddNode("node2")
	ring.AddNode("node3")
	ring.AddNode("node4")

	nodes = ring.GetNodes("key", 2)
	assert.Len(t, nodes, 2)
	assert.Contains(t, ring.Nodes(), nodes[0])
	assert.Contains(t, ring.Nodes(), nodes[1])

	// Same key should return consistent results
	nodes2 := ring.GetNodes("key", 2)
	assert.Equal(t, nodes, nodes2)

	// Different replication factors
	nodes = ring.GetNodes("key", 1)
	assert.Len(t, nodes, 1)

	nodes = ring.GetNodes("key", 3)
	assert.Len(t, nodes, 3)

	// Request more than available nodes
	nodes = ring.GetNodes("key", 10)
	assert.Len(t, nodes, 4) // All available nodes
}

func TestHashRing_Distribution(t *testing.T) {
	ring := hash.NewHashRing(100) // High virtual nodes for good distribution

	ring.AddNode("node1")
	ring.AddNode("node2")
	ring.AddNode("node3")

	// Test with many keys
	const numKeys = 10000
	nodeCounts := make(map[string]int)

	for i := 0; i < numKeys; i++ {
		key := fmt.Sprintf("key-%d", i)
		node := ring.GetNode(key)
		nodeCounts[node]++
	}

	// Check distribution is reasonably balanced
	total := 0
	for _, count := range nodeCounts {
		total += count
	}

	assert.Equal(t, numKeys, total)

	// Each node should get roughly equal share (within 20% tolerance)
	expectedPerNode := numKeys / 3
	tolerance := expectedPerNode / 5 // 20% tolerance

	for node, count := range nodeCounts {
		assert.True(t,
			count >= expectedPerNode-tolerance && count <= expectedPerNode+tolerance,
			"Node %s has %d keys, expected around %d", node, count, expectedPerNode)
	}
}

func TestHashRing_Nodes(t *testing.T) {
	ring := hash.NewHashRing(10)

	assert.Empty(t, ring.Nodes())

	ring.AddNode("node1")
	ring.AddNode("node2")

	nodes := ring.Nodes()
	assert.Len(t, nodes, 2)
	assert.Contains(t, nodes, "node1")
	assert.Contains(t, nodes, "node2")

	ring.RemoveNode("node1")
	nodes = ring.Nodes()
	assert.Len(t, nodes, 1)
	assert.Contains(t, nodes, "node2")
	assert.NotContains(t, nodes, "node1")
}

func TestHashRing_Consistency(t *testing.T) {
	ring1 := hash.NewHashRing(10)
	ring2 := hash.NewHashRing(10)

	// Add nodes in same order
	ring1.AddNode("node1")
	ring1.AddNode("node2")
	ring1.AddNode("node3")

	ring2.AddNode("node1")
	ring2.AddNode("node2")
	ring2.AddNode("node3")

	// Same keys should map to same nodes
	for i := 0; i < 100; i++ {
		key := fmt.Sprintf("key-%d", i)
		assert.Equal(t, ring1.GetNode(key), ring2.GetNode(key))
		assert.Equal(t, ring1.GetNodes(key, 2), ring2.GetNodes(key, 2))
	}
}

func BenchmarkHashRing_GetNode(b *testing.B) {
	ring := hash.NewHashRing(100)
	ring.AddNode("node1")
	ring.AddNode("node2")
	ring.AddNode("node3")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		key := fmt.Sprintf("key-%d", i)
		_ = ring.GetNode(key)
	}
}

func BenchmarkHashRing_GetNodes(b *testing.B) {
	ring := hash.NewHashRing(100)
	ring.AddNode("node1")
	ring.AddNode("node2")
	ring.AddNode("node3")

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		key := fmt.Sprintf("key-%d", i)
		_ = ring.GetNodes(key, 2)
	}
}

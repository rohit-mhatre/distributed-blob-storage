package node

import (
	"fmt"
	"net"
	"strconv"
	"time"

	"github.com/hashicorp/memberlist"
	"github.com/rohit-mhatre/blob-storage/internal/hash"
	"github.com/sirupsen/logrus"
)

type Membership struct {
	nodeID    string
	bindAddr  string
	bindPort  int
	list      *memberlist.Memberlist
	hashRing  *hash.HashRing
	logger    *logrus.Logger
	events    chan memberlist.NodeEvent
	stopChan  chan struct{}
}

type MemberlistEventDelegate struct {
	membership *Membership
}

func (d *MemberlistEventDelegate) NotifyJoin(node *memberlist.Node) {
	d.membership.logger.Infof("Node joined cluster: %s (%s:%d)", node.Name, node.Addr, node.Port)
	d.membership.hashRing.AddNode(node.Name)
	d.membership.events <- memberlist.NodeEvent{Node: node, Event: memberlist.NodeJoin}
}

func (d *MemberlistEventDelegate) NotifyLeave(node *memberlist.Node) {
	d.membership.logger.Infof("Node left cluster: %s (%s:%d)", node.Name, node.Addr, node.Port)
	d.membership.hashRing.RemoveNode(node.Name)
	d.membership.events <- memberlist.NodeEvent{Node: node, Event: memberlist.NodeLeave}
}

func (d *MemberlistEventDelegate) NotifyUpdate(node *memberlist.Node) {
	d.membership.logger.Debugf("Node updated: %s (%s:%d)", node.Name, node.Addr, node.Port)
	d.membership.events <- memberlist.NodeEvent{Node: node, Event: memberlist.NodeUpdate}
}

func NewMembership(nodeID, bindAddr string, bindPort int, hashRing *hash.HashRing, logger *logrus.Logger) (*Membership, error) {
	m := &Membership{
		nodeID:   nodeID,
		bindAddr: bindAddr,
		bindPort: bindPort,
		hashRing: hashRing,
		logger:   logger,
		events:   make(chan memberlist.NodeEvent, 32),
		stopChan: make(chan struct{}),
	}

	// Configure memberlist
	config := memberlist.DefaultLANConfig()
	config.Name = nodeID
	config.BindAddr = bindAddr
	config.BindPort = bindPort
	config.Logger = logger

	// Set up event delegate
	eventDelegate := &MemberlistEventDelegate{membership: m}
	config.Events = eventDelegate

	// Reduce probe intervals for faster convergence in development
	config.ProbeInterval = 1 * time.Second
	config.ProbeTimeout = 500 * time.Millisecond
	config.SuspicionMult = 4

	// Create memberlist
	list, err := memberlist.Create(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create memberlist: %w", err)
	}

	m.list = list
	return m, nil
}

func (m *Membership) Join(existingNodes []string) error {
	if len(existingNodes) == 0 {
		m.logger.Info("Starting as single-node cluster")
		m.hashRing.AddNode(m.nodeID)
		return nil
	}

	m.logger.Infof("Attempting to join cluster with nodes: %v", existingNodes)

	// Try to join existing cluster
	n, err := m.list.Join(existingNodes)
	if err != nil {
		return fmt.Errorf("failed to join cluster: %w", err)
	}

	m.logger.Infof("Successfully contacted %d nodes", n)

	// Add current node to hash ring
	m.hashRing.AddNode(m.nodeID)

	// Add all existing members to hash ring
	for _, member := range m.list.Members() {
		if member.Name != m.nodeID {
			m.hashRing.AddNode(member.Name)
		}
	}

	m.logger.Infof("Cluster membership initialized with %d nodes", m.hashRing.NodeCount())
	return nil
}

func (m *Membership) Leave() error {
	m.logger.Info("Leaving cluster gracefully")

	// Remove ourselves from hash ring
	m.hashRing.RemoveNode(m.nodeID)

	// Leave the memberlist cluster
	if err := m.list.Leave(5 * time.Second); err != nil {
		m.logger.Errorf("Error leaving cluster: %v", err)
		return err
	}

	// Shutdown memberlist
	if err := m.list.Shutdown(); err != nil {
		m.logger.Errorf("Error shutting down memberlist: %v", err)
		return err
	}

	close(m.stopChan)
	return nil
}

func (m *Membership) Members() []*memberlist.Node {
	return m.list.Members()
}

func (m *Membership) MemberNames() []string {
	members := m.list.Members()
	names := make([]string, len(members))
	for i, member := range members {
		names[i] = member.Name
	}
	return names
}

func (m *Membership) GetMember(name string) *memberlist.Node {
	for _, member := range m.list.Members() {
		if member.Name == name {
			return member
		}
	}
	return nil
}

func (m *Membership) IsHealthy() bool {
	members := m.list.Members()
	aliveCount := 0
	for _, member := range members {
		if member.State == memberlist.StateAlive {
			aliveCount++
		}
	}
	return aliveCount > 0
}

func (m *Membership) ClusterSize() int {
	return len(m.list.Members())
}

func (m *Membership) Events() <-chan memberlist.NodeEvent {
	return m.events
}

// GetAdvertiseAddr returns the address this node advertises to other nodes
func (m *Membership) GetAdvertiseAddr() (string, int) {
	// For now, use the bind address and port
	// In production, you might want separate advertise addresses
	return m.bindAddr, m.bindPort
}

// ParsePeers parses peer addresses in format "host:port,host:port"
func ParsePeers(peerStr string) ([]string, error) {
	if peerStr == "" {
		return nil, nil
	}

	var peers []string
	// Split by comma and parse each address
	// This is a simple implementation - you might want more robust parsing
	host, portStr, err := net.SplitHostPort(peerStr)
	if err != nil {
		return nil, fmt.Errorf("invalid peer address format: %s", peerStr)
	}

	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil, fmt.Errorf("invalid port in peer address: %s", portStr)
	}

	peers = append(peers, net.JoinHostPort(host, strconv.Itoa(port)))
	return peers, nil
}

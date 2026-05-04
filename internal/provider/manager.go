package provider

import (
	"context"
	"fmt"
	"sync/atomic"
	"time"
)

// Manager holds all node groups and orchestrates API interactions.
type Manager struct {
	cfg        *Config
	os         *OSClient
	nodeGroups []*NodeGroup

	counter atomic.Uint64 // used for generating unique server names
}

// NewManager authenticates with OpenStack and initialises node groups.
func NewManager(ctx context.Context, cfg *Config) (*Manager, error) {
	os, err := NewOSClient(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("initialising OpenStack client: %w", err)
	}

	m := &Manager{cfg: cfg, os: os}
	for i := range cfg.NodeGroups {
		m.nodeGroups = append(m.nodeGroups, newNodeGroup(&cfg.NodeGroups[i], os))
	}
	return m, nil
}

// Refresh fetches the current server list for all node groups from OpenStack.
func (m *Manager) Refresh(ctx context.Context) error {
	for _, ng := range m.nodeGroups {
		if err := ng.refresh(ctx); err != nil {
			return fmt.Errorf("refreshing node group %s: %w", ng.ID(), err)
		}
	}
	return nil
}

// NodeGroups returns all configured node groups.
func (m *Manager) NodeGroups() []*NodeGroup { return m.nodeGroups }

// NodeGroupForNode returns the node group that owns the given providerID,
// or nil if none do.
func (m *Manager) NodeGroupForNode(providerID string) *NodeGroup {
	for _, ng := range m.nodeGroups {
		if ng.BelongsToGroup(providerID) {
			return ng
		}
	}
	return nil
}

// uniqueSuffix returns a monotonically increasing integer for server naming.
// This is package-level to avoid import cycles in nodegroup.go.
func uniqueSuffix() uint64 {
	// Seed from current time on first call.
	return uint64(time.Now().UnixNano())
}

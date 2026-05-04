package provider

import (
	"context"
	"fmt"
	"sync"
)

// NodeGroup manages a group of Switch Cloud VMs that act as Kubernetes nodes.
// Node group membership is tracked via Nova server metadata.
type NodeGroup struct {
	cfg *NodeGroupConfig
	os  *OSClient

	mu      sync.RWMutex
	servers []Server // cached server list; refreshed by Manager.Refresh
}

func newNodeGroup(cfg *NodeGroupConfig, os *OSClient) *NodeGroup {
	return &NodeGroup{cfg: cfg, os: os}
}

// ID returns the unique identifier for this node group.
func (ng *NodeGroup) ID() string { return ng.cfg.ID }

// MinSize returns the minimum number of nodes in this group.
func (ng *NodeGroup) MinSize() int { return ng.cfg.MinSize }

// MaxSize returns the maximum number of nodes in this group.
func (ng *NodeGroup) MaxSize() int { return ng.cfg.MaxSize }

// TargetSize returns the current number of nodes (ACTIVE + BUILD).
func (ng *NodeGroup) TargetSize() int {
	ng.mu.RLock()
	defer ng.mu.RUnlock()
	return len(ng.servers)
}

// Nodes returns provider IDs for all nodes in this group.
func (ng *NodeGroup) Nodes() []string {
	ng.mu.RLock()
	defer ng.mu.RUnlock()
	ids := make([]string, len(ng.servers))
	for i, s := range ng.servers {
		ids[i] = providerID(s.ID)
	}
	return ids
}

// IncreaseSize creates delta new servers in this node group.
func (ng *NodeGroup) IncreaseSize(ctx context.Context, delta int, userData []byte) error {
	if delta <= 0 {
		return fmt.Errorf("delta must be positive, got %d", delta)
	}
	if ng.TargetSize()+delta > ng.cfg.MaxSize {
		return fmt.Errorf("increasing size by %d would exceed maxSize %d", delta, ng.cfg.MaxSize)
	}

	for i := 0; i < delta; i++ {
		name := fmt.Sprintf("%s-%d", ng.cfg.ID, uniqueSuffix())
		_, _, err := ng.os.CreateServer(ctx, CreateServerOpts{
			Name:              name,
			NodeGroupID:       ng.cfg.ID,
			FlavorName:        ng.cfg.FlavorName,
			ImageID:           ng.cfg.ImageID,
			NetworkID:         ng.cfg.NetworkID,
			SecurityGroups:    ng.cfg.SecurityGroups,
			FloatingIPNetwork: ng.cfg.FloatingIPNetwork,
			UserData:          userData,
		})
		if err != nil {
			return fmt.Errorf("creating server %d/%d for group %s: %w", i+1, delta, ng.cfg.ID, err)
		}
	}
	return nil
}

// DeleteNode deletes the server identified by providerID from this node group.
func (ng *NodeGroup) DeleteNode(ctx context.Context, nodeProviderID string) error {
	serverID := serverIDFromProviderID(nodeProviderID)
	if serverID == "" {
		return fmt.Errorf("cannot parse providerID: %s", nodeProviderID)
	}
	return ng.os.DeleteServer(ctx, serverID)
}

// BelongsToGroup returns true if the given providerID belongs to this node group.
func (ng *NodeGroup) BelongsToGroup(nodeProviderID string) bool {
	ng.mu.RLock()
	defer ng.mu.RUnlock()
	sid := serverIDFromProviderID(nodeProviderID)
	for _, s := range ng.servers {
		if s.ID == sid {
			return true
		}
	}
	return false
}

// refresh updates the cached server list from OpenStack.
func (ng *NodeGroup) refresh(ctx context.Context) error {
	srvs, err := ng.os.ListGroupServers(ctx, ng.cfg.ID)
	if err != nil {
		return err
	}
	ng.mu.Lock()
	ng.servers = srvs
	ng.mu.Unlock()
	return nil
}

// providerID converts a Nova server UUID to the Kubernetes providerID format.
func providerID(serverUUID string) string {
	return "openstack:///" + serverUUID
}

// serverIDFromProviderID extracts the Nova server UUID from a Kubernetes providerID.
func serverIDFromProviderID(id string) string {
	const prefix = "openstack:///"
	if len(id) > len(prefix) && id[:len(prefix)] == prefix {
		return id[len(prefix):]
	}
	return ""
}

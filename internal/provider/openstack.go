package provider

import (
	"context"
	"fmt"
	"time"

	"github.com/gophercloud/gophercloud/v2"
	"github.com/gophercloud/gophercloud/v2/openstack"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/flavors"
	"github.com/gophercloud/gophercloud/v2/openstack/compute/v2/servers"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/external"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/extensions/layer3/floatingips"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/networks"
	"github.com/gophercloud/gophercloud/v2/openstack/networking/v2/ports"
)

const (
	// metaKeyNodeGroup is the Nova server metadata key used to identify which
	// cluster-autoscaler node group a server belongs to.
	metaKeyNodeGroup = "cluster-autoscaler-node-group"

	serverActiveTimeout = 5 * time.Minute
	serverPollInterval  = 5 * time.Second
)

// OSClient wraps gophercloud clients for Nova and Neutron.
type OSClient struct {
	compute    *gophercloud.ServiceClient
	networking *gophercloud.ServiceClient
}

// NewOSClient authenticates with OpenStack using Application Credentials.
func NewOSClient(ctx context.Context, cfg *Config) (*OSClient, error) {
	provider, err := openstack.AuthenticatedClient(ctx, gophercloud.AuthOptions{
		IdentityEndpoint:            cfg.AuthURL,
		ApplicationCredentialID:     cfg.CredID,
		ApplicationCredentialSecret: cfg.CredSecret,
	})
	if err != nil {
		return nil, fmt.Errorf("openstack auth: %w", err)
	}

	computeClient, err := openstack.NewComputeV2(provider, gophercloud.EndpointOpts{Region: cfg.RegionName})
	if err != nil {
		return nil, fmt.Errorf("compute client: %w", err)
	}

	networkClient, err := openstack.NewNetworkV2(provider, gophercloud.EndpointOpts{Region: cfg.RegionName})
	if err != nil {
		return nil, fmt.Errorf("network client: %w", err)
	}

	return &OSClient{compute: computeClient, networking: networkClient}, nil
}

// Server is a Nova server relevant to the autoscaler.
type Server struct {
	ID          string
	Name        string
	Status      string
	NodeGroupID string
}

// ListGroupServers returns all servers belonging to the given node group.
// Filtering is done client-side by checking the server metadata key.
func (c *OSClient) ListGroupServers(ctx context.Context, nodeGroupID string) ([]Server, error) {
	allPages, err := servers.List(c.compute, servers.ListOpts{}).AllPages(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing servers: %w", err)
	}
	all, err := servers.ExtractServers(allPages)
	if err != nil {
		return nil, fmt.Errorf("extracting servers: %w", err)
	}

	result := make([]Server, 0)
	for _, s := range all {
		if s.Metadata[metaKeyNodeGroup] == nodeGroupID {
			result = append(result, Server{
				ID:          s.ID,
				Name:        s.Name,
				Status:      s.Status,
				NodeGroupID: nodeGroupID,
			})
		}
	}
	return result, nil
}

// CreateServerOpts holds parameters for creating a new node group member.
type CreateServerOpts struct {
	Name              string
	NodeGroupID       string
	FlavorName        string
	ImageID           string
	NetworkID         string
	SecurityGroups    []string
	FloatingIPNetwork string // empty = no FIP
	UserData          []byte
}

// CreateServer creates a Nova server with boot volume and optional floating IP.
// Returns the server ID and assigned floating IP (empty if none requested).
func (c *OSClient) CreateServer(ctx context.Context, opts CreateServerOpts) (serverID, fipAddr string, err error) {
	flavorID, err := c.resolveFlavor(ctx, opts.FlavorName)
	if err != nil {
		return "", "", err
	}

	server, err := servers.Create(ctx, c.compute, servers.CreateOpts{
		Name:      opts.Name,
		FlavorRef: flavorID,
		Networks:  []servers.Network{{UUID: opts.NetworkID}},
		Metadata:  map[string]string{metaKeyNodeGroup: opts.NodeGroupID},
		UserData:  opts.UserData,
		SecurityGroups: opts.SecurityGroups,
		BlockDevice: []servers.BlockDevice{
			{
				BootIndex:           0,
				SourceType:          servers.SourceImage,
				DestinationType:     servers.DestinationVolume,
				UUID:                opts.ImageID,
				VolumeSize:          20,
				DeleteOnTermination: true,
			},
		},
	}, nil).Extract()
	if err != nil {
		return "", "", fmt.Errorf("creating server %s: %w", opts.Name, err)
	}

	if err := c.waitForStatus(ctx, server.ID, "ACTIVE"); err != nil {
		_ = servers.Delete(ctx, c.compute, server.ID).ExtractErr()
		return "", "", fmt.Errorf("waiting for server %s ACTIVE: %w", server.ID, err)
	}

	if opts.FloatingIPNetwork == "" {
		return server.ID, "", nil
	}

	fipAddr, err = c.assignFloatingIP(ctx, server.ID, opts.FloatingIPNetwork)
	if err != nil {
		_ = servers.Delete(ctx, c.compute, server.ID).ExtractErr()
		return "", "", fmt.Errorf("assigning floating IP to %s: %w", server.ID, err)
	}

	return server.ID, fipAddr, nil
}

// DeleteServer deletes a Nova server and releases its floating IPs.
func (c *OSClient) DeleteServer(ctx context.Context, serverID string) error {
	if err := c.releaseFloatingIPs(ctx, serverID); err != nil {
		return fmt.Errorf("releasing FIPs for %s: %w", serverID, err)
	}
	return servers.Delete(ctx, c.compute, serverID).ExtractErr()
}

func (c *OSClient) waitForStatus(ctx context.Context, serverID, target string) error {
	deadline := time.Now().Add(serverActiveTimeout)
	for time.Now().Before(deadline) {
		s, err := servers.Get(ctx, c.compute, serverID).Extract()
		if err != nil {
			return err
		}
		if s.Status == target {
			return nil
		}
		if s.Status == "ERROR" {
			return fmt.Errorf("server %s entered ERROR state", serverID)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(serverPollInterval):
		}
	}
	return fmt.Errorf("timeout waiting for server %s to reach %s", serverID, target)
}

func (c *OSClient) resolveFlavor(ctx context.Context, name string) (string, error) {
	allPages, err := flavors.ListDetail(c.compute, flavors.ListOpts{}).AllPages(ctx)
	if err != nil {
		return "", fmt.Errorf("listing flavors: %w", err)
	}
	all, err := flavors.ExtractFlavors(allPages)
	if err != nil {
		return "", fmt.Errorf("extracting flavors: %w", err)
	}
	for _, f := range all {
		if f.Name == name {
			return f.ID, nil
		}
	}
	return "", fmt.Errorf("flavor %q not found", name)
}

func (c *OSClient) assignFloatingIP(ctx context.Context, serverID, networkName string) (string, error) {
	netID, err := c.findExternalNetworkID(ctx, networkName)
	if err != nil {
		return "", err
	}

	fip, err := floatingips.Create(ctx, c.networking, floatingips.CreateOpts{
		FloatingNetworkID: netID,
	}).Extract()
	if err != nil {
		return "", fmt.Errorf("allocating FIP from network %s: %w", networkName, err)
	}

	portID, err := c.getServerPort(ctx, serverID)
	if err != nil {
		_ = floatingips.Delete(ctx, c.networking, fip.ID).ExtractErr()
		return "", err
	}

	_, err = floatingips.Update(ctx, c.networking, fip.ID, floatingips.UpdateOpts{
		PortID: &portID,
	}).Extract()
	if err != nil {
		_ = floatingips.Delete(ctx, c.networking, fip.ID).ExtractErr()
		return "", fmt.Errorf("associating FIP %s to port %s: %w", fip.FloatingIP, portID, err)
	}

	return fip.FloatingIP, nil
}

func (c *OSClient) releaseFloatingIPs(ctx context.Context, serverID string) error {
	portID, err := c.getServerPort(ctx, serverID)
	if err != nil {
		return nil // server may already be deleted
	}

	allPages, err := floatingips.List(c.networking, floatingips.ListOpts{PortID: portID}).AllPages(ctx)
	if err != nil {
		return fmt.Errorf("listing FIPs for port %s: %w", portID, err)
	}
	fips, err := floatingips.ExtractFloatingIPs(allPages)
	if err != nil {
		return fmt.Errorf("extracting FIPs: %w", err)
	}
	for _, fip := range fips {
		if err := floatingips.Delete(ctx, c.networking, fip.ID).ExtractErr(); err != nil {
			return fmt.Errorf("deleting FIP %s: %w", fip.ID, err)
		}
	}
	return nil
}

func (c *OSClient) getServerPort(ctx context.Context, serverID string) (string, error) {
	allPages, err := ports.List(c.networking, ports.ListOpts{DeviceID: serverID}).AllPages(ctx)
	if err != nil {
		return "", fmt.Errorf("listing ports for server %s: %w", serverID, err)
	}
	ps, err := ports.ExtractPorts(allPages)
	if err != nil {
		return "", fmt.Errorf("extracting ports: %w", err)
	}
	if len(ps) == 0 {
		return "", fmt.Errorf("no ports found for server %s", serverID)
	}
	return ps[0].ID, nil
}

func (c *OSClient) findExternalNetworkID(ctx context.Context, name string) (string, error) {
	isExternal := true
	allPages, err := networks.List(c.networking, external.ListOptsExt{
		ListOptsBuilder: networks.ListOpts{Name: name},
		External:        &isExternal,
	}).AllPages(ctx)
	if err != nil {
		return "", fmt.Errorf("listing external networks: %w", err)
	}
	nets, err := networks.ExtractNetworks(allPages)
	if err != nil {
		return "", fmt.Errorf("extracting networks: %w", err)
	}
	if len(nets) == 0 {
		return "", fmt.Errorf("external network %q not found", name)
	}
	return nets[0].ID, nil
}

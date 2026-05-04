package provider

import (
	"fmt"
	"os"

	"sigs.k8s.io/yaml"
)

type Config struct {
	// OpenStack Application Credentials
	AuthURL    string `json:"authURL"`
	RegionName string `json:"regionName"`
	CredID     string `json:"applicationCredentialID"`
	CredSecret string `json:"applicationCredentialSecret"`

	NodeGroups []NodeGroupConfig `json:"nodeGroups"`
}

type NodeGroupConfig struct {
	ID                string   `json:"id"`
	MinSize           int      `json:"minSize"`
	MaxSize           int      `json:"maxSize"`
	FlavorName        string   `json:"flavorName"`
	ImageID           string   `json:"imageID"`
	NetworkID         string   `json:"networkID"`
	SecurityGroups    []string `json:"securityGroups"`
	FloatingIPNetwork string   `json:"floatingIPNetwork"`
	// MachineConfigSecret is the name of a Kubernetes Secret in the same namespace
	// as the autoscaler that contains a "user-data" key with the Talos machine config.
	MachineConfigSecret string `json:"machineConfigSecret"`
}

func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("reading config %s: %w", path, err)
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing config: %w", err)
	}
	if cfg.AuthURL == "" {
		cfg.AuthURL = os.Getenv("OS_AUTH_URL")
	}
	if cfg.RegionName == "" {
		cfg.RegionName = os.Getenv("OS_REGION_NAME")
	}
	if cfg.CredID == "" {
		cfg.CredID = os.Getenv("OS_APPLICATION_CREDENTIAL_ID")
	}
	if cfg.CredSecret == "" {
		cfg.CredSecret = os.Getenv("OS_APPLICATION_CREDENTIAL_SECRET")
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) validate() error {
	if c.AuthURL == "" {
		return fmt.Errorf("authURL is required")
	}
	if c.CredID == "" {
		return fmt.Errorf("applicationCredentialID is required")
	}
	if c.CredSecret == "" {
		return fmt.Errorf("applicationCredentialSecret is required")
	}
	for i, ng := range c.NodeGroups {
		if ng.ID == "" {
			return fmt.Errorf("nodeGroups[%d].id is required", i)
		}
		if ng.MinSize < 0 {
			return fmt.Errorf("nodeGroups[%s].minSize must be >= 0", ng.ID)
		}
		if ng.MaxSize < ng.MinSize {
			return fmt.Errorf("nodeGroups[%s].maxSize must be >= minSize", ng.ID)
		}
		if ng.FlavorName == "" {
			return fmt.Errorf("nodeGroups[%s].flavorName is required", ng.ID)
		}
		if ng.ImageID == "" {
			return fmt.Errorf("nodeGroups[%s].imageID is required", ng.ID)
		}
		if ng.NetworkID == "" {
			return fmt.Errorf("nodeGroups[%s].networkID is required", ng.ID)
		}
		if ng.MachineConfigSecret == "" {
			return fmt.Errorf("nodeGroups[%s].machineConfigSecret is required", ng.ID)
		}
	}
	return nil
}

func (c *Config) NodeGroupByID(id string) *NodeGroupConfig {
	for i := range c.NodeGroups {
		if c.NodeGroups[i].ID == id {
			return &c.NodeGroups[i]
		}
	}
	return nil
}

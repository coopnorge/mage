package kubernetes

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/coopnorge/mage/internal/k8sschemas"
	"gopkg.in/yaml.v3"
)

// ClusterCapability describes the Kubernetes control-plane version and served
// API versions advertised by a cluster for offline Helm templating.
type ClusterCapability struct {
	KubeVersion string   `yaml:"kubeVersion"`
	APIVersions []string `yaml:"apiVersions"`
}

// ClusterCapabilities holds the multi-cluster baseline and per-cluster
// capabilities loaded from coopnorge/k8s-schemas/cluster-capabilities.yaml.
type ClusterCapabilities struct {
	Baseline ClusterCapability            `yaml:"baseline"`
	Clusters map[string]ClusterCapability `yaml:"clusters"`
}

var envClusterAliases = map[string]string{
	"api-dev":               "api-platform-dev",
	"api-prod":              "api-production",
	"management":            "management-prod",
	"management-production": "management-prod",
	"multigateway":          "multigateway-dev",
	"multigw-dev":           "multigateway-dev",
	"multigw-platform-dev":  "multigateway-dev",
	"multigwdev":            "multigateway-dev",
}

// ForEnv returns the cluster capability matching a Helm chart environment name,
// falling back to the conservative multi-cluster baseline when no specific
// cluster matches.
func (c *ClusterCapabilities) ForEnv(env string) ClusterCapability {
	if c == nil {
		return ClusterCapability{}
	}
	if capEntry, ok := c.Clusters[env]; ok {
		return capEntry
	}
	if alias, ok := envClusterAliases[env]; ok {
		if capEntry, ok := c.Clusters[alias]; ok {
			return capEntry
		}
	}
	return c.Baseline
}

// ParseClusterCapabilities parses and validates YAML bytes into a ClusterCapabilities struct.
func ParseClusterCapabilities(data []byte) (*ClusterCapabilities, error) {
	var caps ClusterCapabilities
	if err := yaml.Unmarshal(data, &caps); err != nil {
		return nil, fmt.Errorf("parsing cluster capabilities YAML: %w", err)
	}
	if strings.TrimSpace(caps.Baseline.KubeVersion) == "" {
		return nil, fmt.Errorf("cluster capabilities YAML is missing baseline.kubeVersion")
	}
	for _, name := range slices.Sorted(maps.Keys(caps.Clusters)) {
		if strings.TrimSpace(caps.Clusters[name].KubeVersion) == "" {
			return nil, fmt.Errorf("cluster capabilities YAML: cluster %q is missing kubeVersion", name)
		}
	}
	return &caps, nil
}

// loadClusterCapabilities loads cluster-capabilities.yaml from the resolved
// coopnorge/k8s-schemas checkout. When KUBERNETES_SCHEMAS_SKIP is enabled (on
// public repositories or external fork pull requests), it returns (nil, nil) so
// Helm templating proceeds with Helm's default capabilities.
func loadClusterCapabilities() (*ClusterCapabilities, error) {
	filePath, skipped, err := k8sschemas.ResolveFile(k8sschemas.CapabilitiesFilename)
	if err != nil {
		return nil, err
	}
	if skipped {
		return nil, nil
	}
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return nil, fmt.Errorf("reading cluster capabilities %s: %w", filePath, err)
	}
	return ParseClusterCapabilities(raw)
}

func helmCapabilityFlags(capEntry ClusterCapability) []string {
	flags := []string{}
	if capEntry.KubeVersion != "" {
		flags = append(flags, "--kube-version", capEntry.KubeVersion)
	}
	for _, apiVersion := range capEntry.APIVersions {
		if apiVersion == "" {
			continue
		}
		flags = append(flags, "--api-versions", apiVersion)
	}
	return flags
}

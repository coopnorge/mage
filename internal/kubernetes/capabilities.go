package kubernetes

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// CapabilitiesURLEnv overrides the URL used to fetch cluster capabilities JSON
// (kubeVersion and Helm --api-versions) for offline Helm rendering.
const CapabilitiesURLEnv = "KUBERNETES_CAPABILITIES_URL"

// TODO: Switch kubernetesSchemasRef back to "main" before marking this PR ready
// for review, once coopnorge/kubernetes-schemas#93 and #94 (stack #95) are merged.
const (
	kubernetesSchemasRef          = "chore/sync-cluster-schemas-and-capabilities"
	kubernetesSchemasBaseURL      = "https://raw.githubusercontent.com/coopnorge/kubernetes-schemas/" + kubernetesSchemasRef
	defaultCapabilitiesURL        = kubernetesSchemasBaseURL + "/capabilities.json"
	defaultSchemaLocationTemplate = kubernetesSchemasBaseURL + "/api-platform/{{ .ResourceKind }}{{ .KindSuffix }}.json"
)

// ClusterCapability describes the Kubernetes control-plane version and served
// API versions advertised by a cluster for offline Helm templating.
type ClusterCapability struct {
	KubeVersion string   `json:"kubeVersion"`
	APIVersions []string `json:"apiVersions"`
}

// ClusterCapabilities mirrors capabilities.json hosted in
// coopnorge/kubernetes-schemas.
type ClusterCapabilities struct {
	Baseline ClusterCapability            `json:"baseline"`
	Clusters map[string]ClusterCapability `json:"clusters"`
}

var envClusterAliases = map[string]string{
	"api-dev":               "api-platform-dev",
	"api-prod":              "api-production",
	"management":            "management-prod",
	"management-production": "management-prod",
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

var (
	capabilitiesMu    sync.Mutex
	capabilitiesCache = map[string]*ClusterCapabilities{}
	capabilitiesHTTP  = &http.Client{Timeout: 15 * time.Second}
)

func capabilitiesURL() string {
	if raw := strings.TrimSpace(os.Getenv(CapabilitiesURLEnv)); raw != "" {
		return raw
	}
	return defaultCapabilitiesURL
}

func loadClusterCapabilities(ctx context.Context) (*ClusterCapabilities, error) {
	url := capabilitiesURL()

	capabilitiesMu.Lock()
	if cached, ok := capabilitiesCache[url]; ok {
		capabilitiesMu.Unlock()
		return cached, nil
	}
	capabilitiesMu.Unlock()

	caps, err := fetchClusterCapabilities(ctx, url)
	if err != nil {
		return nil, err
	}

	capabilitiesMu.Lock()
	capabilitiesCache[url] = caps
	capabilitiesMu.Unlock()
	return caps, nil
}

func fetchClusterCapabilities(ctx context.Context, url string) (caps *ClusterCapabilities, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("creating request for cluster capabilities %q: %w", url, err)
	}

	resp, err := capabilitiesHTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching cluster capabilities from %q: %w", url, err)
	}
	defer func() {
		if closeErr := resp.Body.Close(); err == nil && closeErr != nil {
			err = fmt.Errorf("closing response body for %q: %w", url, closeErr)
		}
	}()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching cluster capabilities from %q: unexpected HTTP status %d", url, resp.StatusCode)
	}

	var decoded ClusterCapabilities
	if err := json.NewDecoder(resp.Body).Decode(&decoded); err != nil {
		return nil, fmt.Errorf("decoding cluster capabilities from %q: %w", url, err)
	}
	return &decoded, nil
}

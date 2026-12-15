package kubernetes

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

//go:embed cluster-capabilities.yaml
var embeddedClusterCapabilitiesYAML []byte

const clusterCapabilitiesHeader = "# Cluster Kubernetes versions and served CRD API versions used during offline\n" +
	"# `helm template` rendering. Refresh with: go tool mage updateClusterCapabilities\n\n"

// CapabilityFilters controls which CRDs are recorded by UpdateClusterCapabilitiesFile.
type CapabilityFilters struct {
	IncludeGroups []string `yaml:"includeGroups"`
	IncludeCRDs   []string `yaml:"includeCRDs,omitempty"`
	ExcludeGroups []string `yaml:"excludeGroups,omitempty"`
}

// ClusterCapability describes the Kubernetes control-plane version and served
// API versions advertised by a cluster for offline Helm templating.
type ClusterCapability struct {
	Context     string   `yaml:"context,omitempty"`
	KubeVersion string   `yaml:"kubeVersion"`
	APIVersions []string `yaml:"apiVersions"`
}

// ClusterCapabilities holds the embedded cluster capability snapshot and the
// filter rules used to refresh it.
type ClusterCapabilities struct {
	Filters  CapabilityFilters            `yaml:"filters"`
	Baseline ClusterCapability            `yaml:"baseline"`
	Clusters map[string]ClusterCapability `yaml:"clusters"`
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

// ParseClusterCapabilities parses YAML bytes into a ClusterCapabilities struct.
func ParseClusterCapabilities(data []byte) (*ClusterCapabilities, error) {
	var caps ClusterCapabilities
	if err := yaml.Unmarshal(data, &caps); err != nil {
		return nil, fmt.Errorf("parsing cluster capabilities YAML: %w", err)
	}
	return &caps, nil
}

// FormatClusterCapabilities marshals ClusterCapabilities into deterministic YAML
// with a standard header comment.
func FormatClusterCapabilities(caps *ClusterCapabilities) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString(clusterCapabilitiesHeader)

	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(caps); err != nil {
		if closeErr := enc.Close(); closeErr != nil {
			return nil, fmt.Errorf("encoding cluster capabilities YAML: %w (close: %w)", err, closeErr)
		}
		return nil, fmt.Errorf("encoding cluster capabilities YAML: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("finalizing cluster capabilities YAML: %w", err)
	}
	return buf.Bytes(), nil
}

var (
	embeddedCapsOnce sync.Once
	embeddedCaps     *ClusterCapabilities
	embeddedCapsErr  error
)

func loadEmbeddedClusterCapabilities() (*ClusterCapabilities, error) {
	embeddedCapsOnce.Do(func() {
		embeddedCaps, embeddedCapsErr = ParseClusterCapabilities(embeddedClusterCapabilitiesYAML)
	})
	return embeddedCaps, embeddedCapsErr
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

// MatchesCRD reports whether a CRD should be included based on CapabilityFilters.
func MatchesCRD(crdName, group string, filters CapabilityFilters) bool {
	if slices.Contains(filters.IncludeCRDs, crdName) {
		return true
	}
	for _, pattern := range filters.ExcludeGroups {
		if matched, err := path.Match(pattern, group); err == nil && matched {
			return false
		}
	}
	for _, pattern := range filters.IncludeGroups {
		if matched, err := path.Match(pattern, group); err == nil && matched {
			return true
		}
	}
	return false
}

var gkeSemverRe = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-gke\.(\d+))?(.*)$`)

type semverKey struct {
	major int
	minor int
	patch int
	gke   int
	rest  string
}

func parseSemverKey(version string) semverKey {
	m := gkeSemverRe.FindStringSubmatch(strings.TrimSpace(version))
	if m == nil {
		return semverKey{gke: -1, rest: version}
	}
	major, err := strconv.Atoi(m[1])
	if err != nil {
		return semverKey{gke: -1, rest: version}
	}
	minor, err := strconv.Atoi(m[2])
	if err != nil {
		return semverKey{gke: -1, rest: version}
	}
	patch, err := strconv.Atoi(m[3])
	if err != nil {
		return semverKey{gke: -1, rest: version}
	}
	gke := -1
	if m[4] != "" {
		if parsedGKE, gkeErr := strconv.Atoi(m[4]); gkeErr == nil {
			gke = parsedGKE
		}
	}
	return semverKey{major: major, minor: minor, patch: patch, gke: gke, rest: m[5]}
}

// CompareKubeVersion compares two Kubernetes/GKE version strings in semver order.
func CompareKubeVersion(a, b string) int {
	ka := parseSemverKey(a)
	kb := parseSemverKey(b)
	return cmp.Or(
		cmp.Compare(ka.major, kb.major),
		cmp.Compare(ka.minor, kb.minor),
		cmp.Compare(ka.patch, kb.patch),
		cmp.Compare(ka.gke, kb.gke),
		cmp.Compare(ka.rest, kb.rest),
	)
}

// ComputeBaseline returns the lowest kubeVersion and the sorted intersection of
// apiVersions across all clusters.
func ComputeBaseline(clusters map[string]ClusterCapability) ClusterCapability {
	if len(clusters) == 0 {
		return ClusterCapability{}
	}

	names := make([]string, 0, len(clusters))
	for name := range clusters {
		names = append(names, name)
	}
	slices.Sort(names)

	lowestVersion := ""
	var common map[string]struct{}

	for _, name := range names {
		c := clusters[name]
		if c.KubeVersion != "" && (lowestVersion == "" || CompareKubeVersion(c.KubeVersion, lowestVersion) < 0) {
			lowestVersion = c.KubeVersion
		}
		current := make(map[string]struct{}, len(c.APIVersions))
		for _, v := range c.APIVersions {
			current[v] = struct{}{}
		}
		if common == nil {
			common = current
			continue
		}
		for v := range common {
			if _, ok := current[v]; !ok {
				delete(common, v)
			}
		}
	}

	apiVersions := make([]string, 0, len(common))
	for v := range common {
		apiVersions = append(apiVersions, v)
	}
	slices.Sort(apiVersions)

	return ClusterCapability{
		KubeVersion: lowestVersion,
		APIVersions: apiVersions,
	}
}

type kubectlVersionOutput struct {
	ServerVersion struct {
		GitVersion string `json:"gitVersion"`
		Major      string `json:"major"`
		Minor      string `json:"minor"`
	} `json:"serverVersion"`
}

type kubectlCRDList struct {
	Items []kubectlCRD `json:"items"`
}

type kubectlCRD struct {
	Metadata struct {
		Name string `json:"name"`
	} `json:"metadata"`
	Spec struct {
		Group string `json:"group"`
		Names struct {
			Kind string `json:"kind"`
		} `json:"names"`
		Version  string `json:"version"`
		Versions []struct {
			Name   string `json:"name"`
			Served *bool  `json:"served"`
		} `json:"versions"`
	} `json:"spec"`
}

// ExtractAPIVersions parses `kubectl get crd -o json` output, filters CRDs with
// filters, and returns sorted Helm --api-versions entries for served versions.
func ExtractAPIVersions(crdListJSON []byte, filters CapabilityFilters) ([]string, error) {
	var list kubectlCRDList
	if err := json.Unmarshal(crdListJSON, &list); err != nil {
		return nil, fmt.Errorf("decoding kubectl CRD list JSON: %w", err)
	}

	seen := map[string]struct{}{}
	for _, crd := range list.Items {
		if !MatchesCRD(crd.Metadata.Name, crd.Spec.Group, filters) {
			continue
		}
		group := crd.Spec.Group
		kind := crd.Spec.Names.Kind
		if group == "" || kind == "" {
			continue
		}
		if len(crd.Spec.Versions) > 0 {
			for _, ver := range crd.Spec.Versions {
				if ver.Served != nil && !*ver.Served {
					continue
				}
				if ver.Name == "" {
					continue
				}
				gv := fmt.Sprintf("%s/%s", group, ver.Name)
				seen[gv] = struct{}{}
				seen[fmt.Sprintf("%s/%s", gv, kind)] = struct{}{}
			}
		} else if crd.Spec.Version != "" {
			gv := fmt.Sprintf("%s/%s", group, crd.Spec.Version)
			seen[gv] = struct{}{}
			seen[fmt.Sprintf("%s/%s", gv, kind)] = struct{}{}
		}
	}

	entries := make([]string, 0, len(seen))
	for entry := range seen {
		entries = append(entries, entry)
	}
	slices.Sort(entries)
	return entries, nil
}

// ParseKubectlVersion extracts serverVersion.gitVersion from `kubectl version -o json`.
func ParseKubectlVersion(versionJSON []byte) (string, error) {
	var payload kubectlVersionOutput
	if err := json.Unmarshal(versionJSON, &payload); err != nil {
		return "", fmt.Errorf("decoding kubectl version JSON: %w", err)
	}
	if gv := strings.TrimSpace(payload.ServerVersion.GitVersion); gv != "" {
		return gv, nil
	}
	if payload.ServerVersion.Major != "" && payload.ServerVersion.Minor != "" {
		minorDigits := strings.TrimRightFunc(payload.ServerVersion.Minor, func(r rune) bool {
			return r < '0' || r > '9'
		})
		return fmt.Sprintf("v%s.%s.0", payload.ServerVersion.Major, minorDigits), nil
	}
	return "", fmt.Errorf("kubectl version output did not contain serverVersion")
}

// ClusterFetcher queries a Kubernetes context and returns the raw JSON outputs
// of `kubectl version -o json` and `kubectl get crd -o json`.
type ClusterFetcher func(ctx context.Context, kubeContext string) (versionJSON []byte, crdListJSON []byte, err error)

func fetchClusterWithKubectl(ctx context.Context, kubeContext string) ([]byte, []byte, error) {
	run := func(args ...string) ([]byte, error) {
		fullArgs := []string{}
		if kubeContext != "" {
			fullArgs = append(fullArgs, "--context", kubeContext)
		}
		fullArgs = append(fullArgs, args...)
		cmd := exec.CommandContext(ctx, "kubectl", fullArgs...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = strings.TrimSpace(stdout.String())
			}
			return nil, fmt.Errorf("running kubectl %s: %w (%s)", strings.Join(fullArgs, " "), err, msg)
		}
		return stdout.Bytes(), nil
	}

	versionJSON, err := run("version", "-o", "json")
	if err != nil {
		return nil, nil, err
	}
	crdListJSON, err := run("get", "crd", "-o", "json")
	if err != nil {
		return nil, nil, err
	}
	return versionJSON, crdListJSON, nil
}

// UpdateClusterCapabilitiesFile queries all clusters listed in filePath using
// kubectl, updates their kubeVersion and filtered apiVersions, recomputes
// baseline, and writes the updated YAML back to filePath.
func UpdateClusterCapabilitiesFile(ctx context.Context, filePath string) error {
	return updateClusterCapabilitiesFileWithFetcher(ctx, filePath, fetchClusterWithKubectl)
}

func updateClusterCapabilitiesFileWithFetcher(ctx context.Context, filePath string, fetch ClusterFetcher) error {
	raw, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("reading %s: %w", filePath, err)
	}
	caps, err := ParseClusterCapabilities(raw)
	if err != nil {
		return err
	}
	if len(caps.Clusters) == 0 {
		return fmt.Errorf("no clusters configured in %s", filePath)
	}

	names := make([]string, 0, len(caps.Clusters))
	for name := range caps.Clusters {
		names = append(names, name)
	}
	slices.Sort(names)

	for _, name := range names {
		entry := caps.Clusters[name]
		versionJSON, crdJSON, err := fetch(ctx, entry.Context)
		if err != nil {
			return fmt.Errorf("querying cluster %q (context %q): %w", name, entry.Context, err)
		}
		kubeVersion, err := ParseKubectlVersion(versionJSON)
		if err != nil {
			return fmt.Errorf("parsing version for cluster %q: %w", name, err)
		}
		apiVersions, err := ExtractAPIVersions(crdJSON, caps.Filters)
		if err != nil {
			return fmt.Errorf("extracting API versions for cluster %q: %w", name, err)
		}
		entry.KubeVersion = kubeVersion
		entry.APIVersions = apiVersions
		caps.Clusters[name] = entry
		fmt.Printf("[%s] kubeVersion=%s apiVersions=%d\n", name, kubeVersion, len(apiVersions))
	}

	caps.Baseline = ComputeBaseline(caps.Clusters)
	formatted, err := FormatClusterCapabilities(caps)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filePath, formatted, 0o644); err != nil {
		return fmt.Errorf("writing %s: %w", filePath, err)
	}
	fmt.Printf("Updated %s (baseline kubeVersion=%s, apiVersions=%d)\n", filePath, caps.Baseline.KubeVersion, len(caps.Baseline.APIVersions))
	return nil
}

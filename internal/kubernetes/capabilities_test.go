package kubernetes

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEmbeddedClusterCapabilities(t *testing.T) {
	caps, err := loadEmbeddedClusterCapabilities()
	require.NoError(t, err)
	assert.NotEmpty(t, caps.Baseline.KubeVersion)
	assert.Contains(t, caps.Baseline.APIVersions, "auto.gke.io/v1/AllowlistSynchronizer")
	assert.Contains(t, caps.Baseline.APIVersions, "auto.gke.io/v1/WorkloadAllowlist")
	assert.NotEmpty(t, caps.Clusters)
	for name, cluster := range caps.Clusters {
		assert.NotEmpty(t, cluster.Context, "cluster %s should have context", name)
		assert.NotEmpty(t, cluster.KubeVersion, "cluster %s should have kubeVersion", name)
		assert.NotEmpty(t, cluster.APIVersions, "cluster %s should have apiVersions", name)
	}

	assert.Equal(t, ComputeBaseline(caps.Clusters), caps.Baseline, "embedded baseline should match ComputeBaseline(clusters)")

	formatted, err := FormatClusterCapabilities(caps)
	require.NoError(t, err)
	assert.Equal(t, string(embeddedClusterCapabilitiesYAML), string(formatted), "embedded YAML should match deterministic formatter output")
}

func TestClusterCapabilitiesForEnv(t *testing.T) {
	caps := &ClusterCapabilities{
		Baseline: ClusterCapability{
			KubeVersion: "v1.35.8-gke.1796003",
			APIVersions: []string{"auto.gke.io/v1"},
		},
		Clusters: map[string]ClusterCapability{
			"api-platform-dev": {
				KubeVersion: "v1.36.6-gke.1403000",
				APIVersions: []string{"auto.gke.io/v1", "networking.istio.io/v1beta1/VirtualService"},
			},
			"api-production": {
				KubeVersion: "v1.36.6-gke.1146000",
				APIVersions: []string{"auto.gke.io/v1", "networking.istio.io/v1beta1/VirtualService"},
			},
			"management-prod": {
				KubeVersion: "v1.36.6-gke.1146000",
				APIVersions: []string{"auto.gke.io/v1", "workers.spacelift.io/v1beta1/WorkerPool"},
			},
		},
	}

	tests := []struct {
		name string
		env  string
		want ClusterCapability
	}{
		{name: "exact cluster match", env: "management-prod", want: caps.Clusters["management-prod"]},
		{name: "alias api-prod", env: "api-prod", want: caps.Clusters["api-production"]},
		{name: "alias api-dev", env: "api-dev", want: caps.Clusters["api-platform-dev"]},
		{name: "alias management", env: "management", want: caps.Clusters["management-prod"]},
		{name: "alias management-production", env: "management-production", want: caps.Clusters["management-prod"]},
		{name: "generic env falls back to baseline", env: "staging", want: caps.Baseline},
		{name: "default env falls back to baseline", env: "default", want: caps.Baseline},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, caps.ForEnv(tt.env))
		})
	}

	t.Run("nil receiver returns zero capability", func(t *testing.T) {
		var nilCaps *ClusterCapabilities
		assert.Equal(t, ClusterCapability{}, nilCaps.ForEnv("management-prod"))
	})

	t.Run("alias pointing to missing cluster falls back to baseline", func(t *testing.T) {
		partial := &ClusterCapabilities{
			Baseline: caps.Baseline,
			Clusters: map[string]ClusterCapability{},
		}
		assert.Equal(t, caps.Baseline, partial.ForEnv("api-prod"))
	})
}

func TestParseClusterCapabilitiesError(t *testing.T) {
	_, err := ParseClusterCapabilities([]byte("clusters:\n  bad: [unclosed\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "parsing cluster capabilities YAML")
}

func TestHelmCapabilityFlags(t *testing.T) {
	assert.Empty(t, helmCapabilityFlags(ClusterCapability{}))
	assert.Equal(t,
		[]string{"--kube-version", "v1.36.6-gke.1146000"},
		helmCapabilityFlags(ClusterCapability{KubeVersion: "v1.36.6-gke.1146000"}),
	)
	assert.Equal(t,
		[]string{
			"--kube-version", "v1.36.6-gke.1146000",
			"--api-versions", "auto.gke.io/v1",
			"--api-versions", "auto.gke.io/v1/AllowlistSynchronizer",
		},
		helmCapabilityFlags(ClusterCapability{
			KubeVersion: "v1.36.6-gke.1146000",
			APIVersions: []string{"auto.gke.io/v1", "", "auto.gke.io/v1/AllowlistSynchronizer"},
		}),
	)
}

func TestMatchesCRD(t *testing.T) {
	filters := CapabilityFilters{
		IncludeGroups: []string{"auto.gke.io", "*.istio.io"},
		IncludeCRDs: []string{
			"iampolicies.iam.cnrm.cloud.google.com",
			"providers.pkg.upbound.io",
		},
		ExcludeGroups: []string{"*.upbound.io", "internal.istio.io"},
	}

	assert.True(t, MatchesCRD("allowlistsynchronizers.auto.gke.io", "auto.gke.io", filters))
	assert.True(t, MatchesCRD("virtualservices.networking.istio.io", "networking.istio.io", filters))
	assert.True(t, MatchesCRD("nested.a.b.istio.io", "a.b.istio.io", filters))
	assert.False(t, MatchesCRD("bare.istio.io", "istio.io", filters))
	assert.True(t, MatchesCRD("iampolicies.iam.cnrm.cloud.google.com", "iam.cnrm.cloud.google.com", filters))
	assert.True(t, MatchesCRD("providers.pkg.upbound.io", "pkg.upbound.io", filters), "explicit includeCRDs should override excludeGroups")
	assert.False(t, MatchesCRD("foos.internal.istio.io", "internal.istio.io", filters))
	assert.False(t, MatchesCRD("buckets.storage.cnrm.cloud.google.com", "storage.cnrm.cloud.google.com", filters))
	assert.False(t, MatchesCRD("x.bad", "bad", CapabilityFilters{
		IncludeGroups: []string{"[invalid"},
		ExcludeGroups: []string{"[invalid"},
	}))
}

func TestCompareKubeVersion(t *testing.T) {
	versions := []string{
		"v1.36.6-gke.1146000",
		"v1.35.8-gke.1796003",
		"v1.36.6-gke.900",
		"v1.36.6-gke.100",
		"v1.32.1-gke.1729000",
	}
	slices.SortFunc(versions, CompareKubeVersion)
	assert.Equal(t, []string{
		"v1.32.1-gke.1729000",
		"v1.35.8-gke.1796003",
		"v1.36.6-gke.100",
		"v1.36.6-gke.900",
		"v1.36.6-gke.1146000",
	}, versions)

	assert.Zero(t, CompareKubeVersion("1.36.6", " v1.36.6 "))
	assert.Negative(t, CompareKubeVersion("v1.36.6", "v1.36.6-gke.100"))
	assert.Negative(t, CompareKubeVersion("v1.36.6-alpha", "v1.36.6-beta"))
	assert.Negative(t, CompareKubeVersion("alpha", "beta"))
}

func TestComputeBaseline(t *testing.T) {
	assert.Equal(t, ClusterCapability{}, ComputeBaseline(nil))
	assert.Equal(t, ClusterCapability{}, ComputeBaseline(map[string]ClusterCapability{}))

	single := ComputeBaseline(map[string]ClusterCapability{
		"only": {
			KubeVersion: "v1.36.6-gke.1403000",
			APIVersions: []string{"b/v1", "a/v1"},
		},
	})
	assert.Equal(t, ClusterCapability{
		KubeVersion: "v1.36.6-gke.1403000",
		APIVersions: []string{"a/v1", "b/v1"},
	}, single)

	disjoint := ComputeBaseline(map[string]ClusterCapability{
		"c1": {
			KubeVersion: "",
			APIVersions: []string{"a/v1"},
		},
		"c2": {
			KubeVersion: "v1.36.6-gke.1146000",
			APIVersions: []string{"b/v1"},
		},
	})
	assert.Equal(t, ClusterCapability{
		KubeVersion: "v1.36.6-gke.1146000",
		APIVersions: []string{},
	}, disjoint)
}

func TestExtractAPIVersions(t *testing.T) {
	filters := CapabilityFilters{
		IncludeGroups: []string{"auto.gke.io", "legacy.example.io"},
	}

	t.Run("handles served default, legacy spec.version, invalid entries, and dedupes", func(t *testing.T) {
		raw := []byte(`{"items":[
			{"metadata":{"name":"a.auto.gke.io"},"spec":{"group":"auto.gke.io","names":{"kind":"Allowlist"},"versions":[{"name":"v1"},{"name":"v1alpha1","served":false},{"name":""},{"name":"v1","served":true}]}},
			{"metadata":{"name":"old.legacy.example.io"},"spec":{"group":"legacy.example.io","names":{"kind":"LegacyThing"},"version":"v1beta1"}},
			{"metadata":{"name":"missing-kind.auto.gke.io"},"spec":{"group":"auto.gke.io","names":{"kind":""},"version":"v1"}},
			{"metadata":{"name":"missing-group"},"spec":{"group":"","names":{"kind":"NoGroup"},"version":"v1"}}
		]}`)

		got, err := ExtractAPIVersions(raw, filters)
		require.NoError(t, err)
		assert.Equal(t, []string{
			"auto.gke.io/v1",
			"auto.gke.io/v1/Allowlist",
			"legacy.example.io/v1beta1",
			"legacy.example.io/v1beta1/LegacyThing",
		}, got)
	})

	t.Run("invalid JSON returns error", func(t *testing.T) {
		_, err := ExtractAPIVersions([]byte(`{not-json`), filters)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "decoding kubectl CRD list JSON")
	})
}

func TestParseKubectlVersion(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr string
	}{
		{
			name: "gitVersion with surrounding whitespace",
			raw:  `{"serverVersion":{"gitVersion":"  v1.36.6-gke.1146000  "}}`,
			want: "v1.36.6-gke.1146000",
		},
		{
			name: "fallback to major and minor stripping non-digit suffix",
			raw:  `{"serverVersion":{"major":"1","minor":"36+"}}`,
			want: "v1.36.0",
		},
		{
			name:    "missing serverVersion",
			raw:     `{"serverVersion":{}}`,
			wantErr: "did not contain serverVersion",
		},
		{
			name:    "invalid JSON",
			raw:     `{bad-json`,
			wantErr: "decoding kubectl version JSON",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseKubectlVersion([]byte(tt.raw))
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestUpdateClusterCapabilitiesFile(t *testing.T) {
	tmpFile := filepath.Join(t.TempDir(), "cluster-capabilities.yaml")
	initial := `filters:
  includeGroups:
    - auto.gke.io
    - workers.spacelift.io
clusters:
  api-production:
    context: ctx-api
  management-prod:
    context: ctx-mgmt
`
	require.NoError(t, os.WriteFile(tmpFile, []byte(initial), 0o644))

	fakeFetch := func(_ context.Context, kubeContext string) ([]byte, []byte, error) {
		switch kubeContext {
		case "ctx-mgmt":
			return []byte(`{"serverVersion":{"gitVersion":"v1.36.6-gke.1146000"}}`),
				[]byte(`{"items":[
					{"metadata":{"name":"allowlistsynchronizers.auto.gke.io"},"spec":{"group":"auto.gke.io","names":{"kind":"AllowlistSynchronizer"},"versions":[{"name":"v1","served":true},{"name":"v1alpha1","served":false}]}},
					{"metadata":{"name":"workerpools.workers.spacelift.io"},"spec":{"group":"workers.spacelift.io","names":{"kind":"WorkerPool"},"versions":[{"name":"v1beta1","served":true}]}},
					{"metadata":{"name":"buckets.storage.cnrm.cloud.google.com"},"spec":{"group":"storage.cnrm.cloud.google.com","names":{"kind":"StorageBucket"},"versions":[{"name":"v1beta1","served":true}]}}
				]}`),
				nil
		default:
			return []byte(`{"serverVersion":{"gitVersion":"v1.35.8-gke.1796003"}}`),
				[]byte(`{"items":[
					{"metadata":{"name":"allowlistsynchronizers.auto.gke.io"},"spec":{"group":"auto.gke.io","names":{"kind":"AllowlistSynchronizer"},"versions":[{"name":"v1","served":true}]}}
				]}`),
				nil
		}
	}

	require.NoError(t, updateClusterCapabilitiesFileWithFetcher(t.Context(), tmpFile, fakeFetch))

	raw, err := os.ReadFile(tmpFile)
	require.NoError(t, err)
	got, err := ParseClusterCapabilities(raw)
	require.NoError(t, err)

	assert.Equal(t, "v1.35.8-gke.1796003", got.Baseline.KubeVersion)
	assert.Equal(t, []string{"auto.gke.io/v1", "auto.gke.io/v1/AllowlistSynchronizer"}, got.Baseline.APIVersions)
	assert.Equal(t, "ctx-mgmt", got.Clusters["management-prod"].Context)
	assert.Equal(t, "v1.36.6-gke.1146000", got.Clusters["management-prod"].KubeVersion)
	assert.Contains(t, got.Clusters["management-prod"].APIVersions, "workers.spacelift.io/v1beta1/WorkerPool")
	assert.NotContains(t, got.Clusters["management-prod"].APIVersions, "auto.gke.io/v1alpha1")
}

func TestUpdateClusterCapabilitiesFileErrors(t *testing.T) {
	noopFetch := func(_ context.Context, _ string) ([]byte, []byte, error) {
		return nil, nil, nil
	}

	t.Run("missing file", func(t *testing.T) {
		err := updateClusterCapabilitiesFileWithFetcher(t.Context(), filepath.Join(t.TempDir(), "missing.yaml"), noopFetch)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "reading")
	})

	t.Run("invalid YAML", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "bad.yaml")
		require.NoError(t, os.WriteFile(file, []byte("clusters: [broken\n"), 0o644))
		err := updateClusterCapabilitiesFileWithFetcher(t.Context(), file, noopFetch)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "parsing cluster capabilities YAML")
	})

	t.Run("no clusters configured", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "empty.yaml")
		require.NoError(t, os.WriteFile(file, []byte("filters:\n  includeGroups: [auto.gke.io]\n"), 0o644))
		err := updateClusterCapabilitiesFileWithFetcher(t.Context(), file, noopFetch)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no clusters configured")
	})

	t.Run("fetcher error", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "caps.yaml")
		require.NoError(t, os.WriteFile(file, []byte("clusters:\n  c1:\n    context: ctx-1\n"), 0o644))
		err := updateClusterCapabilitiesFileWithFetcher(t.Context(), file, func(_ context.Context, _ string) ([]byte, []byte, error) {
			return nil, nil, errors.New("connection refused")
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), `querying cluster "c1"`)
		assert.Contains(t, err.Error(), "connection refused")
	})

	t.Run("bad version JSON", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "caps.yaml")
		require.NoError(t, os.WriteFile(file, []byte("clusters:\n  c1:\n    context: ctx-1\n"), 0o644))
		err := updateClusterCapabilitiesFileWithFetcher(t.Context(), file, func(_ context.Context, _ string) ([]byte, []byte, error) {
			return []byte(`{bad`), []byte(`{"items":[]}`), nil
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), `parsing version for cluster "c1"`)
	})

	t.Run("bad CRD JSON", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "caps.yaml")
		require.NoError(t, os.WriteFile(file, []byte("clusters:\n  c1:\n    context: ctx-1\n"), 0o644))
		err := updateClusterCapabilitiesFileWithFetcher(t.Context(), file, func(_ context.Context, _ string) ([]byte, []byte, error) {
			return []byte(`{"serverVersion":{"gitVersion":"v1.36.6-gke.1146000"}}`), []byte(`{bad`), nil
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), `extracting API versions for cluster "c1"`)
	})
}

func TestUpdateClusterCapabilitiesFileWithKubectl(t *testing.T) {
	writeFakeKubectl := func(t *testing.T, script string) {
		t.Helper()
		binDir := t.TempDir()
		kubectlPath := filepath.Join(binDir, "kubectl")
		require.NoError(t, os.WriteFile(kubectlPath, []byte(script), 0o755))
		t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	}

	t.Run("queries kubectl with --context and writes updated YAML", func(t *testing.T) {
		writeFakeKubectl(t, `#!/bin/sh
set -eu
ctx=""
if [ "$1" = "--context" ]; then
  ctx="$2"
  shift 2
fi
if [ "$1" = "version" ]; then
  if [ "$ctx" = "ctx-a" ]; then
    echo '{"serverVersion":{"gitVersion":"v1.36.6-gke.1403000"}}'
  else
    echo '{"serverVersion":{"gitVersion":"v1.36.6-gke.1146000"}}'
  fi
  exit 0
fi
if [ "$1" = "get" ] && [ "$2" = "crd" ]; then
  echo '{"items":[{"metadata":{"name":"allowlistsynchronizers.auto.gke.io"},"spec":{"group":"auto.gke.io","names":{"kind":"AllowlistSynchronizer"},"versions":[{"name":"v1","served":true}]}}]}'
  exit 0
fi
echo "unexpected args: $*" >&2
exit 1
`)
		tmpFile := filepath.Join(t.TempDir(), "cluster-capabilities.yaml")
		initial := `filters:
  includeGroups:
    - auto.gke.io
clusters:
  cluster-a:
    context: ctx-a
  cluster-b:
    context: ctx-b
`
		require.NoError(t, os.WriteFile(tmpFile, []byte(initial), 0o644))

		require.NoError(t, UpdateClusterCapabilitiesFile(t.Context(), tmpFile))

		raw, err := os.ReadFile(tmpFile)
		require.NoError(t, err)
		got, err := ParseClusterCapabilities(raw)
		require.NoError(t, err)
		assert.Equal(t, "v1.36.6-gke.1146000", got.Baseline.KubeVersion)
		assert.Equal(t, "v1.36.6-gke.1403000", got.Clusters["cluster-a"].KubeVersion)
		assert.Equal(t, []string{"auto.gke.io/v1", "auto.gke.io/v1/AllowlistSynchronizer"}, got.Baseline.APIVersions)
	})

	t.Run("surfaces kubectl stderr on version failure", func(t *testing.T) {
		writeFakeKubectl(t, `#!/bin/sh
echo "context not found" >&2
exit 1
`)
		_, _, err := fetchClusterWithKubectl(t.Context(), "missing-ctx")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--context missing-ctx version -o json")
		assert.Contains(t, err.Error(), "context not found")
	})

	t.Run("falls back to stdout when stderr is empty on CRD failure", func(t *testing.T) {
		writeFakeKubectl(t, `#!/bin/sh
if [ "$1" = "version" ]; then
  echo '{"serverVersion":{"gitVersion":"v1.36.6-gke.1146000"}}'
  exit 0
fi
echo "forbidden reading CRDs"
exit 1
`)
		_, _, err := fetchClusterWithKubectl(t.Context(), "")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "get crd -o json")
		assert.Contains(t, err.Error(), "forbidden reading CRDs")
	})
}

func TestRenderTemplatesAppliesEmbeddedClusterCapabilities(t *testing.T) {
	caps, err := loadEmbeddedClusterCapabilities()
	require.NoError(t, err)

	chartDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(chartDir, "templates"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(chartDir, "Chart.yaml"),
		[]byte("apiVersion: v2\nname: captest\nversion: 0.1.0\n"),
		0o644,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(chartDir, "values.yaml"),
		[]byte("{}\n"),
		0o644,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(chartDir, "templates", "configmap.yaml"),
		[]byte(`apiVersion: v1
kind: ConfigMap
metadata:
  name: cap-check
data:
  kubeVersion: {{ .Capabilities.KubeVersion.Version | quote }}
  hasAllowlist: {{ .Capabilities.APIVersions.Has "auto.gke.io/v1/AllowlistSynchronizer" | quote }}
  hasWorkloadAllowlist: {{ .Capabilities.APIVersions.Has "auto.gke.io/v1/WorkloadAllowlist" | quote }}
`),
		0o644,
	))

	outFile := filepath.Join(t.TempDir(), "rendered.yaml")
	err = RenderTemplates(HelmChart{
		path:       chartDir,
		env:        "management-prod",
		valueFiles: []string{"values.yaml"},
	}, outFile, false)
	require.NoError(t, err)

	rendered, err := os.ReadFile(outFile)
	require.NoError(t, err)
	assert.Contains(t, string(rendered), `kubeVersion: "`+caps.ForEnv("management-prod").KubeVersion+`"`)
	assert.Contains(t, string(rendered), `hasAllowlist: "true"`)
	assert.Contains(t, string(rendered), `hasWorkloadAllowlist: "true"`)
}

// TestRenderTemplatesCapabilitiesDiffFromPlainHelm demonstrates concrete ways
// offline rendering behaves differently with embedded cluster capabilities
// compared to plain `helm template`:
//   - GKE Autopilot CRD-gated manifests (e.g. AllowlistSynchronizer) now render
//     instead of being silently skipped.
//   - `.Capabilities.KubeVersion.Version` reflects the real GKE `-gke.*`
//     control-plane version instead of Helm's compiled default client version.
//   - `semverCompare` evaluates GKE prerelease semantics accurately (`>=1.30.0`
//     is false on `-gke.*`, whereas `>=1.30.0-0` is true).
//   - Built-in Kubernetes APIs remain available alongside injected CRDs.
func TestRenderTemplatesCapabilitiesDiffFromPlainHelm(t *testing.T) {
	caps, err := loadEmbeddedClusterCapabilities()
	require.NoError(t, err)

	chartDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(chartDir, "templates"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(chartDir, "Chart.yaml"),
		[]byte("apiVersion: v2\nname: capdiff\nversion: 0.1.0\n"),
		0o644,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(chartDir, "values.yaml"),
		[]byte("{}\n"),
		0o644,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(chartDir, "templates", "allowlist.yaml"),
		[]byte(`{{- if .Capabilities.APIVersions.Has "auto.gke.io/v1/AllowlistSynchronizer" }}
apiVersion: auto.gke.io/v1
kind: AllowlistSynchronizer
metadata:
  name: datadog-allowlist
spec:
  allowlistPaths:
    - Datadog/datadog-agent/*
{{- end }}
`),
		0o644,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(chartDir, "templates", "configmap.yaml"),
		[]byte(`apiVersion: v1
kind: ConfigMap
metadata:
  name: version-probe
data:
  kubeVersion: {{ .Capabilities.KubeVersion.Version | quote }}
  semverGe130: {{ semverCompare ">=1.30.0" .Capabilities.KubeVersion.Version | quote }}
  semverGe130Prerelease: {{ semverCompare ">=1.30.0-0" .Capabilities.KubeVersion.Version | quote }}
  hasAppsV1: {{ .Capabilities.APIVersions.Has "apps/v1" | quote }}
  hasNetworkingV1: {{ .Capabilities.APIVersions.Has "networking.k8s.io/v1" | quote }}
  hasPolicyV1: {{ .Capabilities.APIVersions.Has "policy/v1" | quote }}
`),
		0o644,
	))

	// Pre-PR behavior: plain `helm template` with no --kube-version / --api-versions.
	plainRendered, _, err := helm.Run(nil, chartDir, "template", "--values", "values.yaml", ".")
	require.NoError(t, err)
	assert.NotContains(t, plainRendered, "kind: AllowlistSynchronizer", "plain helm template skips GKE CRD-gated manifests")
	assert.NotContains(t, plainRendered, "-gke.", "plain helm template uses Helm's default non-GKE KubeVersion")
	assert.Contains(t, plainRendered, `semverGe130: "true"`)
	assert.Contains(t, plainRendered, `semverGe130Prerelease: "true"`)
	assert.Contains(t, plainRendered, `hasAppsV1: "true"`)
	assert.Contains(t, plainRendered, `hasNetworkingV1: "true"`)
	assert.Contains(t, plainRendered, `hasPolicyV1: "true"`)

	// New behavior: RenderTemplates injects embedded GKE cluster capabilities.
	outFile := filepath.Join(t.TempDir(), "rendered.yaml")
	require.NoError(t, RenderTemplates(HelmChart{
		path:       chartDir,
		env:        "management-prod",
		valueFiles: []string{"values.yaml"},
	}, outFile, false))

	withCapsBytes, err := os.ReadFile(outFile)
	require.NoError(t, err)
	withCaps := string(withCapsBytes)

	assert.Contains(t, withCaps, "apiVersion: auto.gke.io/v1")
	assert.Contains(t, withCaps, "kind: AllowlistSynchronizer")
	assert.Contains(t, withCaps, `kubeVersion: "`+caps.ForEnv("management-prod").KubeVersion+`"`)
	assert.Contains(t, withCaps, `semverGe130: "false"`, "real GKE -gke.* prerelease versions require -0 in semverCompare constraints")
	assert.Contains(t, withCaps, `semverGe130Prerelease: "true"`)
	assert.Contains(t, withCaps, `hasAppsV1: "true"`, "built-in Kubernetes APIs remain available")
	assert.Contains(t, withCaps, `hasNetworkingV1: "true"`, "built-in Kubernetes APIs remain available")
	assert.Contains(t, withCaps, `hasPolicyV1: "true"`, "built-in Kubernetes APIs remain available")
}

// TestRenderTemplatesDiffersByClusterEnv shows how the exact same Helm chart
// renders different Kubernetes resources and control-plane versions depending
// on the target Coop cluster environment (including aliases and baseline
// fallback).
func TestRenderTemplatesDiffersByClusterEnv(t *testing.T) {
	caps, err := loadEmbeddedClusterCapabilities()
	require.NoError(t, err)

	chartDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(chartDir, "templates"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(chartDir, "Chart.yaml"),
		[]byte("apiVersion: v2\nname: multicluster\nversion: 0.1.0\n"),
		0o644,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(chartDir, "values.yaml"),
		[]byte("{}\n"),
		0o644,
	))
	require.NoError(t, os.WriteFile(
		filepath.Join(chartDir, "templates", "resources.yaml"),
		[]byte(`apiVersion: v1
kind: ConfigMap
metadata:
  name: env-info
data:
  kubeVersion: {{ .Capabilities.KubeVersion.Version | quote }}
{{- if .Capabilities.APIVersions.Has "auto.gke.io/v1/AllowlistSynchronizer" }}
---
apiVersion: auto.gke.io/v1
kind: AllowlistSynchronizer
metadata:
  name: shared-allowlist
{{- end }}
{{- if .Capabilities.APIVersions.Has "networking.istio.io/v1beta1/VirtualService" }}
---
apiVersion: networking.istio.io/v1beta1
kind: VirtualService
metadata:
  name: api-vs
{{- end }}
{{- if .Capabilities.APIVersions.Has "gateway.networking.k8s.io/v1beta1/HTTPRoute" }}
---
apiVersion: gateway.networking.k8s.io/v1beta1
kind: HTTPRoute
metadata:
  name: api-http-route
{{- end }}
{{- if .Capabilities.APIVersions.Has "workers.spacelift.io/v1beta1/WorkerPool" }}
---
apiVersion: workers.spacelift.io/v1beta1
kind: WorkerPool
metadata:
  name: mgmt-pool
{{- end }}
{{- if .Capabilities.APIVersions.Has "argoproj.io/v1alpha1/Application" }}
---
apiVersion: argoproj.io/v1alpha1
kind: Application
metadata:
  name: argo-app
{{- end }}
{{- if .Capabilities.APIVersions.Has "argoproj.io/v1alpha1/ApplicationSet" }}
---
apiVersion: argoproj.io/v1alpha1
kind: ApplicationSet
metadata:
  name: argo-appset
{{- end }}
{{- if .Capabilities.APIVersions.Has "keda.sh/v1alpha1/ScaledObject" }}
---
apiVersion: keda.sh/v1alpha1
kind: ScaledObject
metadata:
  name: keda-scaler
{{- end }}
`),
		0o644,
	))

	tests := []struct {
		name            string
		env             string
		wantKubeVersion string
		wantKinds       []string
		absentKinds     []string
	}{
		{
			name:            "api-prod alias maps to api-production (Istio + Gateway API + KEDA, no Spacelift/ArgoCD)",
			env:             "api-prod",
			wantKubeVersion: caps.Clusters["api-production"].KubeVersion,
			wantKinds:       []string{"AllowlistSynchronizer", "VirtualService", "HTTPRoute", "ScaledObject"},
			absentKinds:     []string{"WorkerPool", "Application", "ApplicationSet"},
		},
		{
			name:            "api-dev alias maps to api-platform-dev (newer GKE version, Istio + KEDA, no Gateway API)",
			env:             "api-dev",
			wantKubeVersion: caps.Clusters["api-platform-dev"].KubeVersion,
			wantKinds:       []string{"AllowlistSynchronizer", "VirtualService", "ScaledObject"},
			absentKinds:     []string{"HTTPRoute", "WorkerPool", "Application", "ApplicationSet"},
		},
		{
			name:            "api-staging (Istio + ArgoCD Application + KEDA, no ApplicationSet/Gateway API)",
			env:             "api-staging",
			wantKubeVersion: caps.Clusters["api-staging"].KubeVersion,
			wantKinds:       []string{"AllowlistSynchronizer", "VirtualService", "Application", "ScaledObject"},
			absentKinds:     []string{"ApplicationSet", "HTTPRoute", "WorkerPool"},
		},
		{
			name:            "management-prod (Spacelift + ArgoCD Application & ApplicationSet + KEDA, no Istio)",
			env:             "management-prod",
			wantKubeVersion: caps.Clusters["management-prod"].KubeVersion,
			wantKinds:       []string{"AllowlistSynchronizer", "WorkerPool", "Application", "ApplicationSet", "ScaledObject"},
			absentKinds:     []string{"VirtualService", "HTTPRoute"},
		},
		{
			name:            "management-staging (Spacelift + ArgoCD, no KEDA/Istio)",
			env:             "management-staging",
			wantKubeVersion: caps.Clusters["management-staging"].KubeVersion,
			wantKinds:       []string{"AllowlistSynchronizer", "WorkerPool", "Application", "ApplicationSet"},
			absentKinds:     []string{"ScaledObject", "VirtualService", "HTTPRoute"},
		},
		{
			name:            "unknown env falls back to conservative baseline (common GKE CRDs only)",
			env:             "staging",
			wantKubeVersion: caps.Baseline.KubeVersion,
			wantKinds:       []string{"AllowlistSynchronizer"},
			absentKinds:     []string{"VirtualService", "HTTPRoute", "WorkerPool", "Application", "ApplicationSet", "ScaledObject"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			outFile := filepath.Join(t.TempDir(), "rendered.yaml")
			require.NoError(t, RenderTemplates(HelmChart{
				path:       chartDir,
				env:        tt.env,
				valueFiles: []string{"values.yaml"},
			}, outFile, false))

			raw, err := os.ReadFile(outFile)
			require.NoError(t, err)
			rendered := string(raw)

			assert.Contains(t, rendered, `kubeVersion: "`+tt.wantKubeVersion+`"`)
			for _, kind := range tt.wantKinds {
				assert.Contains(t, rendered, "kind: "+kind+"\n", "expected %s to render for env %q", kind, tt.env)
			}
			for _, kind := range tt.absentKinds {
				assert.NotContains(t, rendered, "kind: "+kind+"\n", "expected %s NOT to render for env %q", kind, tt.env)
			}
		})
	}
}

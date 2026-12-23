package kubernetes

import (
	"context"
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
}

func TestMatchesCRD(t *testing.T) {
	filters := CapabilityFilters{
		IncludeGroups: []string{"auto.gke.io", "*.istio.io"},
		IncludeCRDs:   []string{"iampolicies.iam.cnrm.cloud.google.com"},
		ExcludeGroups: []string{"*.upbound.io", "internal.istio.io"},
	}

	assert.True(t, MatchesCRD("allowlistsynchronizers.auto.gke.io", "auto.gke.io", filters))
	assert.True(t, MatchesCRD("virtualservices.networking.istio.io", "networking.istio.io", filters))
	assert.True(t, MatchesCRD("iampolicies.iam.cnrm.cloud.google.com", "iam.cnrm.cloud.google.com", filters))
	assert.False(t, MatchesCRD("foos.internal.istio.io", "internal.istio.io", filters))
	assert.False(t, MatchesCRD("buckets.storage.cnrm.cloud.google.com", "storage.cnrm.cloud.google.com", filters))
}

func TestCompareKubeVersion(t *testing.T) {
	versions := []string{
		"v1.36.6-gke.1146000",
		"v1.35.8-gke.1796003",
		"v1.36.6-gke.100",
		"v1.32.1-gke.1729000",
	}
	slices.SortFunc(versions, CompareKubeVersion)
	assert.Equal(t, []string{
		"v1.32.1-gke.1729000",
		"v1.35.8-gke.1796003",
		"v1.36.6-gke.100",
		"v1.36.6-gke.1146000",
	}, versions)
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

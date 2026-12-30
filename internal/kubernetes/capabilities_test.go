package kubernetes

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coopnorge/mage/internal/k8sschemas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
			"multigateway-dev": {
				KubeVersion: "v1.36.6-gke.1403000",
				APIVersions: []string{"auto.gke.io/v1", "gateway.networking.k8s.io/v1/HTTPRoute"},
			},
		},
	}

	tests := []struct {
		name string
		env  string
		want ClusterCapability
	}{
		{name: "exact cluster match", env: "management-prod", want: caps.Clusters["management-prod"]},
		{name: "exact multigateway-dev match", env: "multigateway-dev", want: caps.Clusters["multigateway-dev"]},
		{name: "alias api-prod", env: "api-prod", want: caps.Clusters["api-production"]},
		{name: "alias api-dev", env: "api-dev", want: caps.Clusters["api-platform-dev"]},
		{name: "alias management", env: "management", want: caps.Clusters["management-prod"]},
		{name: "alias management-production", env: "management-production", want: caps.Clusters["management-prod"]},
		{name: "alias mgw-dev", env: "mgw-dev", want: caps.Clusters["multigateway-dev"]},
		{name: "alias multigw-dev", env: "multigw-dev", want: caps.Clusters["multigateway-dev"]},
		{name: "alias multigw-platform-dev", env: "multigw-platform-dev", want: caps.Clusters["multigateway-dev"]},
		{name: "alias multigwdev", env: "multigwdev", want: caps.Clusters["multigateway-dev"]},
		{name: "unqualified multigateway falls back to baseline", env: "multigateway", want: caps.Baseline},
		{name: "generic env falls back to baseline", env: "staging", want: caps.Baseline},
		{name: "default env falls back to baseline", env: "default", want: caps.Baseline},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, caps.ForEnv(tt.env))
		})
	}
}

func TestRenderTemplatesAppliesClusterCapabilities(t *testing.T) {
	schemasRoot := t.TempDir()
	capsYAML := `baseline:
  kubeVersion: v1.35.8-gke.1796003
  apiVersions:
    - auto.gke.io/v1
clusters:
  management-prod:
    kubeVersion: v1.36.6-gke.1146000
    apiVersions:
      - auto.gke.io/v1
      - auto.gke.io/v1/AllowlistSynchronizer
      - auto.gke.io/v1/WorkloadAllowlist
`
	require.NoError(t, os.WriteFile(filepath.Join(schemasRoot, k8sschemas.CapabilitiesFilename), []byte(capsYAML), 0o600))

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

	t.Run("injects kubeVersion and apiVersions from KUBERNETES_SCHEMAS_DIR", func(t *testing.T) {
		t.Setenv(k8sschemas.SkipEnv, "false")
		t.Setenv(k8sschemas.DirEnv, schemasRoot)

		outFile := filepath.Join(t.TempDir(), "rendered.yaml")
		err := RenderTemplates(HelmChart{
			path:       chartDir,
			env:        "management-prod",
			valueFiles: []string{"values.yaml"},
		}, outFile, false)
		require.NoError(t, err)

		rendered, err := os.ReadFile(outFile)
		require.NoError(t, err)
		assert.Contains(t, string(rendered), `kubeVersion: "v1.36.6-gke.1146000"`)
		assert.Contains(t, string(rendered), `hasAllowlist: "true"`)
		assert.Contains(t, string(rendered), `hasWorkloadAllowlist: "true"`)
	})

	t.Run("renders cleanly without custom capabilities when KUBERNETES_SCHEMAS_SKIP is enabled", func(t *testing.T) {
		t.Setenv(k8sschemas.SkipEnv, "true")
		t.Setenv(k8sschemas.DirEnv, "")

		outFile := filepath.Join(t.TempDir(), "rendered.yaml")
		err := RenderTemplates(HelmChart{
			path:       chartDir,
			env:        "management-prod",
			valueFiles: []string{"values.yaml"},
		}, outFile, false)
		require.NoError(t, err)

		rendered, err := os.ReadFile(outFile)
		require.NoError(t, err)
		assert.Contains(t, string(rendered), `hasAllowlist: "false"`)
	})

	t.Run("fails closed in CI when neither KUBERNETES_SCHEMAS_DIR nor KUBERNETES_SCHEMAS_SKIP is set", func(t *testing.T) {
		t.Setenv("CI", "true")
		t.Setenv(k8sschemas.SkipEnv, "")
		t.Setenv(k8sschemas.DirEnv, "")

		outFile := filepath.Join(t.TempDir(), "rendered.yaml")
		err := RenderTemplates(HelmChart{
			path:       chartDir,
			env:        "management-prod",
			valueFiles: []string{"values.yaml"},
		}, outFile, false)
		require.Error(t, err)
		assert.Contains(t, err.Error(), k8sschemas.DirEnv)
	})

	t.Run("fails closed when cluster-capabilities.yaml is invalid", func(t *testing.T) {
		badRoot := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(badRoot, k8sschemas.CapabilitiesFilename), []byte("{}\n"), 0o600))
		t.Setenv(k8sschemas.SkipEnv, "false")
		t.Setenv(k8sschemas.DirEnv, badRoot)

		outFile := filepath.Join(t.TempDir(), "rendered.yaml")
		err := RenderTemplates(HelmChart{
			path:       chartDir,
			env:        "management-prod",
			valueFiles: []string{"values.yaml"},
		}, outFile, false)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "missing baseline.kubeVersion")
	})
}

func TestParseClusterCapabilitiesValidation(t *testing.T) {
	_, err := ParseClusterCapabilities([]byte(""))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "missing baseline.kubeVersion")

	_, err = ParseClusterCapabilities([]byte("baseline:\n  kubeVersion: v1.36.6-gke.1146000\nclusters:\n  api-production:\n    kubeVersion: \"\"\n"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), `cluster "api-production" is missing kubeVersion`)

	_, err = ParseClusterCapabilities([]byte(":\tnot: yaml"))
	require.Error(t, err)
}

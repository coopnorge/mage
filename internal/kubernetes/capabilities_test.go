package kubernetes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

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

func TestHelmCapabilityFlags(t *testing.T) {
	assert.Empty(t, helmCapabilityFlags(ClusterCapability{}))
	assert.Equal(
		t,
		[]string{
			"--kube-version", "v1.36.6-gke.1146000",
			"--api-versions", "auto.gke.io/v1/AllowlistSynchronizer",
			"--api-versions", "auto.gke.io/v1/WorkloadAllowlist",
		},
		helmCapabilityFlags(ClusterCapability{
			KubeVersion: "v1.36.6-gke.1146000",
			APIVersions: []string{
				"auto.gke.io/v1/AllowlistSynchronizer",
				"",
				"auto.gke.io/v1/WorkloadAllowlist",
			},
		}),
	)
}

func TestLoadClusterCapabilitiesCachingAndErrors(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(`{
			"baseline": {"kubeVersion": "v1.36.6-gke.1146000", "apiVersions": ["auto.gke.io/v1/AllowlistSynchronizer"]},
			"clusters": {}
		}`))
		assert.NoError(t, err)
	}))
	defer srv.Close()

	t.Setenv(CapabilitiesURLEnv, srv.URL)

	first, err := loadClusterCapabilities(context.Background())
	require.NoError(t, err)
	second, err := loadClusterCapabilities(context.Background())
	require.NoError(t, err)

	assert.Equal(t, first, second)
	assert.Equal(t, int32(1), hits.Load())
	assert.Equal(t, "v1.36.6-gke.1146000", first.Baseline.KubeVersion)

	errSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer errSrv.Close()

	t.Setenv(CapabilitiesURLEnv, errSrv.URL)
	_, err = loadClusterCapabilities(context.Background())
	assert.Error(t, err)
}

func TestRenderTemplatesAppliesClusterCapabilities(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, err := w.Write([]byte(`{
			"baseline": {
				"kubeVersion": "v1.36.6-gke.1146000",
				"apiVersions": [
					"auto.gke.io/v1/AllowlistSynchronizer",
					"auto.gke.io/v1/WorkloadAllowlist"
				]
			},
			"clusters": {}
		}`))
		assert.NoError(t, err)
	}))
	defer srv.Close()
	t.Setenv(CapabilitiesURLEnv, srv.URL)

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
}

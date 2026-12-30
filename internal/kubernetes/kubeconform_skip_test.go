package kubernetes

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coopnorge/mage/internal/k8sschemas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestIsSkippableCustomResourceGVK(t *testing.T) {
	tests := []struct {
		name       string
		apiVersion string
		kind       string
		want       bool
	}{
		{name: "core ConfigMap", apiVersion: "v1", kind: "ConfigMap", want: false},
		{name: "core typo kind", apiVersion: "v1", kind: "ConfgMap", want: false},
		{name: "apps Deployment", apiVersion: "apps/v1", kind: "Deployment", want: false},
		{name: "apps typo kind", apiVersion: "apps/v1", kind: "Deploymnt", want: false},
		{name: "typo single-label group", apiVersion: "appz/v1", kind: "Deployment", want: false},
		{name: "builtin networking.k8s.io Ingress", apiVersion: "networking.k8s.io/v1", kind: "Ingress", want: false},
		{name: "builtin networking.k8s.io typo", apiVersion: "networking.k8s.io/v1", kind: "Ingrss", want: false},
		{name: "builtin rbac typo", apiVersion: "rbac.authorization.k8s.io/v1", kind: "Rol", want: false},
		{name: "apiextensions typo kind", apiVersion: "apiextensions.k8s.io/v1", kind: "CustomResourceDefiniton", want: false},
		{name: "apiextensions CustomResourceDefinition", apiVersion: "apiextensions.k8s.io/v1", kind: "CustomResourceDefinition", want: true},
		{name: "Istio VirtualService", apiVersion: "networking.istio.io/v1", kind: "VirtualService", want: true},
		{name: "Gateway API HTTPRoute", apiVersion: "gateway.networking.k8s.io/v1", kind: "HTTPRoute", want: true},
		{name: "External Secrets ExternalSecret", apiVersion: "external-secrets.io/v1", kind: "ExternalSecret", want: true},
		{name: "GKE ManagedCertificate", apiVersion: "networking.gke.io/v1", kind: "ManagedCertificate", want: true},
		{name: "missing kind", apiVersion: "networking.istio.io/v1", kind: "", want: false},
		{name: "comma in kind rejected", apiVersion: "networking.istio.io/v1", kind: "VirtualService,Deploymnt", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isSkippableCustomResourceGVK(tt.apiVersion, tt.kind))
		})
	}
}

func TestCollectCustomResourceSkipGVKs(t *testing.T) {
	dir := t.TempDir()
	manifest := `# leading comment
---
apiVersion: v1
kind: ConfigMap
metadata:
  name: cm
---
apiVersion: apps/v1
kind: Deploymnt
metadata:
  name: typo
---
apiVersion: networking.istio.io/v1
kind: VirtualService
metadata:
  name: vs
---
apiVersion: v1
kind: List
items:
  - apiVersion: gateway.networking.k8s.io/v1
    kind: HTTPRoute
    metadata:
      name: route
  - apiVersion: networking.k8s.io/v1
    kind: Ingrss
    metadata:
      name: bad-ingress
---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: foos.example.com
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "rendered.yaml"), []byte(manifest), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "malformed.yaml"), []byte("not: [valid: yaml"), 0o600))

	got, err := collectCustomResourceSkipGVKs(dir, []string{"rendered.yaml", "malformed.yaml"})
	require.NoError(t, err)
	assert.Equal(t, []string{
		"apiextensions.k8s.io/v1/CustomResourceDefinition",
		"gateway.networking.k8s.io/v1/HTTPRoute",
		"networking.istio.io/v1/VirtualService",
	}, got)
}

func writeTestHelmChart(t *testing.T, templateYAML string) HelmChart {
	t.Helper()
	chartDir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(chartDir, "templates"), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(chartDir, "Chart.yaml"),
		[]byte("apiVersion: v2\nname: test-chart\nversion: 0.1.0\n"),
		0o600,
	))
	require.NoError(t, os.WriteFile(filepath.Join(chartDir, "values.yaml"), []byte("{}\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(chartDir, "templates", "manifest.yaml"), []byte(templateYAML), 0o600))
	return HelmChart{
		path:       chartDir,
		env:        "default",
		valueFiles: []string{"values.yaml"},
	}
}

func TestValidateWithKubeConformSkipMode(t *testing.T) {
	t.Run("skips custom resources while validating built-in resources", func(t *testing.T) {
		t.Setenv(k8sschemas.SkipEnv, "true")
		t.Setenv(k8sschemas.DirEnv, "")

		chart := writeTestHelmChart(t, `apiVersion: v1
kind: ConfigMap
metadata:
  name: valid-cm
data:
  key: value
---
apiVersion: networking.istio.io/v1
kind: VirtualService
metadata:
  name: example-vs
spec:
  hosts:
    - example.coop.no
---
apiVersion: apiextensions.k8s.io/v1
kind: CustomResourceDefinition
metadata:
  name: foos.example.com
`)
		assert.NoError(t, ValidateWithKubeConform(chart))
	})

	t.Run("fails on unknown built-in resource kind even when Coop schemas are skipped", func(t *testing.T) {
		t.Setenv(k8sschemas.SkipEnv, "true")
		t.Setenv(k8sschemas.DirEnv, "")

		chart := writeTestHelmChart(t, `apiVersion: apps/v1
kind: Deploymnt
metadata:
  name: bad-deployment
`)
		assert.Error(t, ValidateWithKubeConform(chart))
	})

	t.Run("fails on unknown dotted built-in group resource kind when Coop schemas are skipped", func(t *testing.T) {
		t.Setenv(k8sschemas.SkipEnv, "true")
		t.Setenv(k8sschemas.DirEnv, "")

		chart := writeTestHelmChart(t, `apiVersion: networking.k8s.io/v1
kind: Ingrss
metadata:
  name: bad-ingress
`)
		assert.Error(t, ValidateWithKubeConform(chart))
	})

	t.Run("fails on unknown built-in kind inside v1/List alongside custom resource when skipped", func(t *testing.T) {
		t.Setenv(k8sschemas.SkipEnv, "true")
		t.Setenv(k8sschemas.DirEnv, "")

		chart := writeTestHelmChart(t, `apiVersion: v1
kind: List
items:
  - apiVersion: networking.istio.io/v1
    kind: VirtualService
    metadata:
      name: example-vs
  - apiVersion: apps/v1
    kind: Deploymnt
    metadata:
      name: bad-deployment
`)
		assert.Error(t, ValidateWithKubeConform(chart))
	})
}

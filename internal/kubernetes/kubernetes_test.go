package kubernetes

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coopnorge/mage/internal/core"
	"github.com/coopnorge/mage/internal/k8sschemas"
	"github.com/magefile/mage/sh"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFindHelmCharts(t *testing.T) {
	tests := []struct {
		name string // description of this test case
		// Named input parameters for target function.
		workdir string
		want    []HelmChart
		wantErr bool
	}{
		{
			name:    "Should find all relevant charts with envs and values.yaml-only charts",
			workdir: "testdata/repo",
			want: []HelmChart{
				{
					path:       "infrastructure/kubernetes/helm/charts/charta",
					env:        "production",
					valueFiles: []string{"values.yaml", "values-production.yaml"},
				},
				{
					path:       "infrastructure/kubernetes/helm/charts/charta",
					env:        "staging",
					valueFiles: []string{"values.yaml", "values-staging.yaml"},
				},
				{
					path:       "infrastructure/kubernetes/helm/charts/charta",
					env:        "production-fail",
					valueFiles: []string{"values.yaml", "values-production-fail.yaml"},
				},
				{
					path:       "infrastructure/kubernetes/helm/charts/chartb",
					env:        "dev",
					valueFiles: []string{"values.yaml", "values-dev.yaml"},
				},
				{
					path:       "infrastructure/kubernetes/helm/charts/chartb",
					env:        "this-dev",
					valueFiles: []string{"values.yaml", "values-this-dev.yaml"},
				},
				{
					path:       "infrastructure/kubernetes/helm/charts/chartc",
					env:        "default",
					valueFiles: []string{"values.yaml"},
				},
				{
					path:       "infrastructure/kubernetes/helm/charts/chartd",
					env:        "default",
					valueFiles: []string{"values.yaml"},
				},
			},
			wantErr: false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(tt.workdir)
			got, gotErr := FindHelmCharts(".")
			assert.NoError(t, gotErr)
			assert.ElementsMatch(t, tt.want, got)
		})
	}

	t.Run("Should keep distinct cluster-prefixed value files sharing an environment suffix separate", func(t *testing.T) {
		root := t.TempDir()
		chartDir := filepath.Join(root, "kubernetes", "datadog-wrapper")
		require.NoError(t, os.MkdirAll(chartDir, 0o755))

		files := []string{
			"Chart.yaml",
			"values.yaml",
			"values-api-dev.yaml",
			"values-api-prod.yaml",
			"values-api-staging.yaml",
			"values-management-prod.yaml",
			"values-management-staging.yaml",
			"values-multigateway.yaml",
		}
		for _, f := range files {
			require.NoError(t, os.WriteFile(filepath.Join(chartDir, f), []byte("---\n"), 0o644))
		}

		t.Chdir(root)
		got, err := FindHelmCharts(".")
		require.NoError(t, err)

		want := []HelmChart{
			{path: "kubernetes/datadog-wrapper", env: "api-dev", valueFiles: []string{"values.yaml", "values-api-dev.yaml"}},
			{path: "kubernetes/datadog-wrapper", env: "api-prod", valueFiles: []string{"values.yaml", "values-api-prod.yaml"}},
			{path: "kubernetes/datadog-wrapper", env: "api-staging", valueFiles: []string{"values.yaml", "values-api-staging.yaml"}},
			{path: "kubernetes/datadog-wrapper", env: "management-prod", valueFiles: []string{"values.yaml", "values-management-prod.yaml"}},
			{path: "kubernetes/datadog-wrapper", env: "management-staging", valueFiles: []string{"values.yaml", "values-management-staging.yaml"}},
			{path: "kubernetes/datadog-wrapper", env: "multigateway", valueFiles: []string{"values.yaml", "values-multigateway.yaml"}},
		}
		assert.ElementsMatch(t, want, got)
	})

	t.Run("Should work without a base values.yaml file", func(t *testing.T) {
		root := t.TempDir()
		chartDir := filepath.Join(root, "charts", "nobase")
		require.NoError(t, os.MkdirAll(chartDir, 0o755))
		for _, f := range []string{"Chart.yaml", "values-prod.yaml", "values-staging.yaml"} {
			require.NoError(t, os.WriteFile(filepath.Join(chartDir, f), []byte("---\n"), 0o644))
		}

		t.Chdir(root)
		got, err := FindHelmCharts(".")
		require.NoError(t, err)

		want := []HelmChart{
			{path: "charts/nobase", env: "prod", valueFiles: []string{"values-prod.yaml"}},
			{path: "charts/nobase", env: "staging", valueFiles: []string{"values-staging.yaml"}},
		}
		assert.ElementsMatch(t, want, got)
	})

	t.Run("Should detect suffix-style <env>-values.yaml files", func(t *testing.T) {
		root := t.TempDir()
		chartDir := filepath.Join(root, "external-secrets-wrapper")
		require.NoError(t, os.MkdirAll(chartDir, 0o755))

		files := []string{
			"Chart.yaml",
			"values.yaml",
			"management-values.yaml",
			"management-staging-values.yaml",
			"api-dev-values.yaml",
			"api-staging-values.yaml",
			"api-production-values.yaml",
			"multigw-platform-dev-values.yaml",
		}
		for _, f := range files {
			require.NoError(t, os.WriteFile(filepath.Join(chartDir, f), []byte("---\n"), 0o644))
		}

		t.Chdir(root)
		got, err := FindHelmCharts(".")
		require.NoError(t, err)

		want := []HelmChart{
			{path: "external-secrets-wrapper", env: "api-dev", valueFiles: []string{"values.yaml", "api-dev-values.yaml"}},
			{path: "external-secrets-wrapper", env: "api-production", valueFiles: []string{"values.yaml", "api-production-values.yaml"}},
			{path: "external-secrets-wrapper", env: "api-staging", valueFiles: []string{"values.yaml", "api-staging-values.yaml"}},
			{path: "external-secrets-wrapper", env: "management", valueFiles: []string{"values.yaml", "management-values.yaml"}},
			{path: "external-secrets-wrapper", env: "management-staging", valueFiles: []string{"values.yaml", "management-staging-values.yaml"}},
			{path: "external-secrets-wrapper", env: "multigw-platform-dev", valueFiles: []string{"values.yaml", "multigw-platform-dev-values.yaml"}},
		}
		assert.Equal(t, want, got)
	})

	t.Run("Should detect suffix-style <env>-values.yaml files without a base values.yaml", func(t *testing.T) {
		root := t.TempDir()
		chartDir := filepath.Join(root, "infrastructure", "kubernetes", "backstage")
		require.NoError(t, os.MkdirAll(chartDir, 0o755))

		for _, f := range []string{"Chart.yaml", "management-staging-values.yaml", "management-production-values.yaml"} {
			require.NoError(t, os.WriteFile(filepath.Join(chartDir, f), []byte("---\n"), 0o644))
		}

		t.Chdir(root)
		got, err := FindHelmCharts(".")
		require.NoError(t, err)

		want := []HelmChart{
			{path: "infrastructure/kubernetes/backstage", env: "management-production", valueFiles: []string{"management-production-values.yaml"}},
			{path: "infrastructure/kubernetes/backstage", env: "management-staging", valueFiles: []string{"management-staging-values.yaml"}},
		}
		assert.Equal(t, want, got)
	})

	t.Run("Should support mixed prefix and suffix value files for distinct environments", func(t *testing.T) {
		root := t.TempDir()
		chartDir := filepath.Join(root, "charts", "mixed")
		require.NoError(t, os.MkdirAll(chartDir, 0o755))

		for _, f := range []string{"Chart.yaml", "values.yaml", "values-dev.yaml", "production-values.yaml"} {
			require.NoError(t, os.WriteFile(filepath.Join(chartDir, f), []byte("---\n"), 0o644))
		}

		t.Chdir(root)
		got, err := FindHelmCharts(".")
		require.NoError(t, err)

		want := []HelmChart{
			{path: "charts/mixed", env: "dev", valueFiles: []string{"values.yaml", "values-dev.yaml"}},
			{path: "charts/mixed", env: "production", valueFiles: []string{"values.yaml", "production-values.yaml"}},
		}
		assert.Equal(t, want, got)
	})

	t.Run("Should error when prefix and suffix value files collide on the same environment", func(t *testing.T) {
		root := t.TempDir()
		chartDir := filepath.Join(root, "charts", "collision")
		require.NoError(t, os.MkdirAll(chartDir, 0o755))

		for _, f := range []string{"Chart.yaml", "values.yaml", "values-staging.yaml", "staging-values.yaml"} {
			require.NoError(t, os.WriteFile(filepath.Join(chartDir, f), []byte("---\n"), 0o644))
		}

		t.Chdir(root)
		got, err := FindHelmCharts(".")
		require.Error(t, err)
		assert.Nil(t, got)
		assert.Contains(t, err.Error(), `duplicate helm environment "staging"`)
	})

	t.Run("Should handle values-values.yaml once and ignore empty-env filenames", func(t *testing.T) {
		root := t.TempDir()
		chartDir := filepath.Join(root, "charts", "edge")
		require.NoError(t, os.MkdirAll(chartDir, 0o755))

		for _, f := range []string{"Chart.yaml", "values.yaml", "values-values.yaml", "values-.yaml", "-values.yaml"} {
			require.NoError(t, os.WriteFile(filepath.Join(chartDir, f), []byte("---\n"), 0o644))
		}

		t.Chdir(root)
		got, err := FindHelmCharts(".")
		require.NoError(t, err)

		want := []HelmChart{
			{path: "charts/edge", env: "values", valueFiles: []string{"values.yaml", "values-values.yaml"}},
		}
		assert.Equal(t, want, got)
	})

	t.Run("Should skip unpacked subcharts inside charts directory", func(t *testing.T) {
		tmpDir := t.TempDir()
		parentDir := filepath.Join(tmpDir, "kubernetes", "my-chart")
		subchartDir := filepath.Join(parentDir, "charts", "subchart")
		require.NoError(t, os.MkdirAll(subchartDir, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(parentDir, "Chart.yaml"), []byte("apiVersion: v2\nname: my-chart\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(parentDir, "values.yaml"), []byte("{}\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(subchartDir, "Chart.yaml"), []byte("apiVersion: v2\nname: subchart\n"), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(subchartDir, "values.yaml"), []byte("{}\n"), 0o600))

		t.Chdir(tmpDir)
		got, err := FindHelmCharts(".")
		require.NoError(t, err)
		assert.Equal(t, []HelmChart{
			{
				path:       filepath.Join("kubernetes", "my-chart"),
				env:        "default",
				valueFiles: []string{"values.yaml"},
			},
		}, got)
	})
}

func TestRenderHelmChart(t *testing.T) {
	tests := []struct {
		name  string
		chart HelmChart
	}{
		{
			name: "simple chart should render",
			chart: HelmChart{
				env:        "staging",
				path:       "internal/kubernetes/testdata/repo/infrastructure/kubernetes/helm/charts/charta",
				valueFiles: []string{"values.yaml", "values-staging.yaml"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(k8sschemas.SkipEnv, "true")
			t.Setenv(k8sschemas.DirEnv, "")
			dir, cleanup, err := core.MkdirTemp()
			assert.NoError(t, err, "failed to create temp dir %s", err)
			assert.NoError(t, RenderTemplates(tt.chart, dir, false), "failed to render template")
			assert.NoError(t, sh.RunV("git", "--no-pager", "diff", "--no-index", dir, "testdata/ref-data/chart-a-staging/"))
			t.Cleanup(cleanup)
		})
	}
}

func TestKubeConform(t *testing.T) {
	schemasRoot := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(schemasRoot, k8sschemas.SubdirAPIPlatform), 0o755))
	require.NoError(t, os.WriteFile(
		filepath.Join(schemasRoot, k8sschemas.CapabilitiesFilename),
		[]byte("baseline:\n  kubeVersion: v1.36.6-gke.1146000\n  apiVersions: []\nclusters: {}\n"),
		0o600,
	))

	tests := []struct {
		name    string
		chart   HelmChart
		skip    bool
		wantErr bool
	}{
		{
			name: "KubeConform should pass with local schemas dir",
			chart: HelmChart{
				env:        "staging",
				path:       "internal/kubernetes/testdata/repo/infrastructure/kubernetes/helm/charts/charta",
				valueFiles: []string{"values.yaml", "values-staging.yaml"},
			},
			wantErr: false,
		},
		{
			name: "KubeConform should fail with local schemas dir",
			chart: HelmChart{
				env:        "production",
				path:       "internal/kubernetes/testdata/repo/infrastructure/kubernetes/helm/charts/charta",
				valueFiles: []string{"values.yaml", "values-production-fail.yaml"},
			},
			wantErr: true,
		},
		{
			name: "KubeConform should pass when Coop schemas are skipped",
			chart: HelmChart{
				env:        "staging",
				path:       "internal/kubernetes/testdata/repo/infrastructure/kubernetes/helm/charts/charta",
				valueFiles: []string{"values.yaml", "values-staging.yaml"},
			},
			skip:    true,
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.skip {
				t.Setenv(k8sschemas.SkipEnv, "true")
				t.Setenv(k8sschemas.DirEnv, "")
			} else {
				t.Setenv(k8sschemas.SkipEnv, "")
				t.Setenv(k8sschemas.DirEnv, schemasRoot)
			}
			err := ValidateWithKubeConform(tt.chart)
			if tt.wantErr {
				assert.Error(t, err, tt.name)
			} else {
				assert.NoError(t, err, tt.name)
			}
		})
	}
}

func TestKubeScore(t *testing.T) {
	tests := []struct {
		name    string
		chart   HelmChart
		wantErr bool
	}{
		{
			name: "KubeScore should pass",
			chart: HelmChart{
				env:        "staging",
				path:       "internal/kubernetes/testdata/repo/infrastructure/kubernetes/helm/charts/chartc",
				valueFiles: []string{"values.yaml"},
			},
			wantErr: false,
		},
		{
			name: "KubeScore should fail",
			chart: HelmChart{
				env:        "production",
				path:       "internal/kubernetes/testdata/repo/infrastructure/kubernetes/helm/charts/chartc",
				valueFiles: []string{"values.yaml", "inject-fail.yaml"},
			},
			wantErr: true,
		},
		{
			name: "No cpu limits should pass",
			chart: HelmChart{
				env:        "production",
				path:       "internal/kubernetes/testdata/repo/infrastructure/kubernetes/helm/charts/chartd",
				valueFiles: []string{"values.yaml"},
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(k8sschemas.SkipEnv, "true")
			t.Setenv(k8sschemas.DirEnv, "")
			err := ValidateWithKubeScore(tt.chart)
			if tt.wantErr {
				assert.Error(t, err, tt.name)
			} else {
				assert.NoError(t, err, tt.name)
			}
		})
	}
}

func TestSkipKubeScore(t *testing.T) {
	t.Run("SkipKubeScore env parsing", func(t *testing.T) {
		tests := []struct {
			name  string
			value string
			want  bool
		}{
			{name: "unset or empty", value: "", want: false},
			{name: "false", value: "false", want: false},
			{name: "zero", value: "0", want: false},
			{name: "invalid", value: "not-a-bool", want: false},
			{name: "true", value: "true", want: true},
			{name: "one", value: "1", want: true},
			{name: "TRUE", value: "TRUE", want: true},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Setenv(SkipKubeScoreEnv, tt.value)
				assert.Equal(t, tt.want, SkipKubeScore())
			})
		}
	})

	t.Run("ValidateWithKubeScore skips failing chart when enabled", func(t *testing.T) {
		t.Setenv(SkipKubeScoreEnv, "true")
		chart := HelmChart{
			env:        "production",
			path:       "internal/kubernetes/testdata/repo/infrastructure/kubernetes/helm/charts/chartc",
			valueFiles: []string{"values.yaml", "inject-fail.yaml"},
		}
		assert.NoError(t, ValidateWithKubeScore(chart))
	})
}

func TestTemplateRender(t *testing.T) {
	tests := []struct {
		name    string
		title   string
		summary string
		diff    string
		limit   int
		want    string
	}{
		{
			name:    "Template should render",
			title:   "Diff for testing",
			summary: "Some stuff changed",
			diff: `@@ spec.hosts.0 @@
# networking.istio.io/v1beta1/ServiceEntry/coop
! ± value change
- api.staging.coopa
+ api.staging.coop`,
			limit: 64000,
			want:  "### Kubernetes templates for Diff for testing\n\n<details><summary>Some stuff changed</summary>\n\n```diff\n@@ spec.hosts.0 @@\n# networking.istio.io/v1beta1/ServiceEntry/coop\n! ± value change\n- api.staging.coopa\n+ api.staging.coop\n```\n</details>\n",
		},
		{
			name:    "Template should cutoff",
			title:   "Diff for testing",
			summary: "Some stuff changed",
			diff: `@@ spec.hosts.0 @@
# networking.istio.io/v1beta1/ServiceEntry/coop
! ± value change
- api.staging.coopa
+ api.staging.coop`,
			limit: 60,
			want:  "### Kubernetes templates for Diff for testing\n\n<details><summary>Some stuff changed</summary>\n# !!NOTE diff has been cut of because it is longer than 60. Full diff is in action log.\n```diff\n@@ spec.hosts.0 @@\n# networking.istio.io/v1beta1/ServiceEntr\n```\n</details>\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			diff, err := diffMarkdownTemplate(tt.title, tt.summary, tt.diff, tt.limit)
			assert.NoError(t, err, tt.name)
			assert.Equal(t, tt.want, diff)
		})
	}
}

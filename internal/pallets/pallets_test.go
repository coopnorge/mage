package pallets

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/coopnorge/mage/internal/k8sschemas"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidatePalletOwners(t *testing.T) {
	tests := []struct {
		name        string
		owner       string
		kind        string
		wantErr     bool
		errContains string
	}{
		{name: "owner from component", owner: "team-a"},
		{name: "owner from system", owner: "team-b"},
		{name: "unknown owner", owner: "team-c", wantErr: true, errContains: "does not match an owner"},
		{name: "non-string owner", owner: "42", wantErr: true, errContains: "spec.owner must be a non-empty string"},
		{name: "missing owner", owner: "", wantErr: false},
		{name: "null owner", owner: "null", wantErr: true, errContains: "spec.owner must be a non-empty string"},
		{name: "other pallet kind ignores owner", owner: "", kind: "BranchProtection", wantErr: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			require.NoError(t, os.WriteFile("catalog-info.yaml", []byte(`apiVersion: backstage.io/v1alpha1
kind: System
metadata:
  name: system-name
spec:
  owner: team-b
---
apiVersion: backstage.io/v1alpha1
kind: Component
metadata:
  name: component-name
spec:
  type: service
  lifecycle: production
  owner: team-a
`), 0o600))

			palletDir := filepath.Join(dir, ".pallet")
			require.NoError(t, os.Mkdir(palletDir, 0o700))
			kind := tt.kind
			if kind == "" {
				kind = "RepositoryConfig"
			}
			pallet := "apiVersion: github.coop.no/v1alpha1\nkind: " + kind + "\nspec:\n"
			if tt.owner != "" {
				pallet += "  owner: " + tt.owner + "\n"
			}
			palletPath := filepath.Join(palletDir, "config.yaml")
			require.NoError(t, os.WriteFile(palletPath, []byte(pallet), 0o600))

			err := validatePalletOwners([]string{palletPath})
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.errContains)
				return
			}
			assert.NoError(t, err)
		})
	}
}

func TestGetPalletFilesOnlyYAML(t *testing.T) {
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir(".pallet", 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(".pallet", "config.yaml"), []byte("kind: RepositoryConfig\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(".pallet", "README.md"), []byte("# Pallets\n"), 0o600))

	files, err := getPalletFiles()
	require.NoError(t, err)
	assert.Equal(t, []string{filepath.Join(".pallet", "config.yaml")}, files)
}

func TestHasChanges(t *testing.T) {
	tests := []struct {
		name         string
		changedFiles string
		want         bool
	}{
		{name: "pallet file", changedFiles: ".pallet/config.yaml", want: true},
		{name: "devtools kubernetes dockerfile", changedFiles: "devtools/kubernetes.Dockerfile", want: true},
		{name: "devtools dockerfile", changedFiles: "devtools/Dockerfile", want: true},
		{name: "docker-compose dockerfile", changedFiles: "docker-compose/Dockerfile", want: true},
		{name: "docker-compose kubernetes dockerfile", changedFiles: "docker-compose/kubernetes.Dockerfile", want: true},
		{name: "go.mod", changedFiles: "go.mod", want: true},
		{name: "workflow file", changedFiles: ".github/workflows/ci.yaml", want: true},
		{name: "unrelated file", changedFiles: "README.md", want: false},
		{name: "unrelated dockerfile", changedFiles: "Dockerfile", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			require.NoError(t, os.Mkdir(".pallet", 0o700))
			require.NoError(t, os.WriteFile(filepath.Join(".pallet", "config.yaml"), []byte("kind: RepositoryConfig\n"), 0o600))
			t.Setenv("CHANGED_FILES", tt.changedFiles)

			got, err := HasChanges()
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestValidateWithSchemasSkipAndLocalDir(t *testing.T) {
	t.Run("skips kubeconform when KUBERNETES_SCHEMAS_SKIP is enabled but still validates owners", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)
		t.Setenv(k8sschemas.SkipEnv, "true")
		t.Setenv(k8sschemas.DirEnv, "")

		require.NoError(t, os.WriteFile("catalog-info.yaml", []byte(`apiVersion: backstage.io/v1alpha1
kind: Component
metadata:
  name: my-comp
spec:
  type: service
  lifecycle: production
  owner: team-a
`), 0o600))
		require.NoError(t, os.Mkdir(".pallet", 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(".pallet", "gitconfig.yaml"), []byte(`apiVersion: github.coop.no/v1alpha1
kind: RepositoryConfig
metadata:
  name: my-repo
spec:
  owner: team-a
`), 0o600))

		require.NoError(t, Validate())

		// Owner mismatch should still fail even when kubeconform schemas are skipped.
		require.NoError(t, os.WriteFile(filepath.Join(".pallet", "gitconfig.yaml"), []byte(`apiVersion: github.coop.no/v1alpha1
kind: RepositoryConfig
metadata:
  name: my-repo
spec:
  owner: unknown-team
`), 0o600))
		err := Validate()
		require.Error(t, err)
		assert.Contains(t, err.Error(), "does not match an owner")
	})

	t.Run("validates against local KUBERNETES_SCHEMAS_DIR", func(t *testing.T) {
		dir := t.TempDir()
		t.Chdir(dir)

		schemasRoot := t.TempDir()
		palletsSchemaDir := filepath.Join(schemasRoot, k8sschemas.SubdirPallets)
		require.NoError(t, os.Mkdir(palletsSchemaDir, 0o755))
		require.NoError(t, os.WriteFile(
			filepath.Join(palletsSchemaDir, "repositoryconfig-github-v1alpha1.json"),
			[]byte(`{
  "type": "object",
  "required": ["apiVersion", "kind", "metadata", "spec"],
  "properties": {
    "apiVersion": { "type": "string" },
    "kind": { "type": "string" },
    "metadata": { "type": "object" },
    "spec": {
      "type": "object",
      "additionalProperties": false,
      "properties": {
        "owner": { "type": "string" }
      }
    }
  }
}`),
			0o600,
		))

		t.Setenv(k8sschemas.SkipEnv, "")
		t.Setenv(k8sschemas.DirEnv, schemasRoot)

		require.NoError(t, os.WriteFile("catalog-info.yaml", []byte(`apiVersion: backstage.io/v1alpha1
kind: Component
metadata:
  name: my-comp
spec:
  type: service
  lifecycle: production
  owner: team-a
`), 0o600))
		require.NoError(t, os.Mkdir(".pallet", 0o700))
		require.NoError(t, os.WriteFile(filepath.Join(".pallet", "gitconfig.yaml"), []byte(`apiVersion: github.coop.no/v1alpha1
kind: RepositoryConfig
metadata:
  name: my-repo
spec:
  owner: team-a
`), 0o600))

		require.NoError(t, Validate())

		// Unknown spec property must fail kubeconform validation against the local schema.
		require.NoError(t, os.WriteFile(filepath.Join(".pallet", "gitconfig.yaml"), []byte(`apiVersion: github.coop.no/v1alpha1
kind: RepositoryConfig
metadata:
  name: my-repo
spec:
  owner: team-a
  unexpectedField: true
`), 0o600))
		require.Error(t, Validate())
	})
}

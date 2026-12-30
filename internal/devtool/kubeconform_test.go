package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestKubeconformSchemaLocationMounts(t *testing.T) {
	workdir := t.TempDir()
	apiSchemasDir := t.TempDir()
	palletSchemasDir := t.TempDir()
	relSchemasDir := filepath.Join(workdir, "schemas")
	require.NoError(t, os.Mkdir(relSchemasDir, 0o755))

	const tpl = "{{ .ResourceKind }}{{ .KindSuffix }}.json"

	tests := []struct {
		name           string
		args           []string
		wantVolumeArgs []string
		wantArgs       []string
	}{
		{
			name:           "default and remote URLs are untouched",
			args:           []string{"-schema-location", "default", "--schema-location", "https://example.com/{{ .ResourceKind }}.json", "manifest.yaml"},
			wantVolumeArgs: nil,
			wantArgs:       []string{"-schema-location", "default", "--schema-location", "https://example.com/{{ .ResourceKind }}.json", "manifest.yaml"},
		},
		{
			name:           "local absolute template with double-dash flag",
			args:           []string{"-schema-location", "default", "--schema-location", filepath.Join(apiSchemasDir, tpl), "manifest.yaml"},
			wantVolumeArgs: []string{"--volume", fmt.Sprintf("%s:/schemas-0:ro", apiSchemasDir)},
			wantArgs:       []string{"-schema-location", "default", "--schema-location", "/schemas-0/" + tpl, "manifest.yaml"},
		},
		{
			name:           "local absolute template with equals form",
			args:           []string{"--schema-location=" + filepath.Join(apiSchemasDir, tpl), "-schema-location=" + filepath.Join(palletSchemasDir, tpl)},
			wantVolumeArgs: []string{"--volume", fmt.Sprintf("%s:/schemas-0:ro", apiSchemasDir), "--volume", fmt.Sprintf("%s:/schemas-1:ro", palletSchemasDir)},
			wantArgs:       []string{"--schema-location=/schemas-0/" + tpl, "-schema-location=/schemas-1/" + tpl},
		},
		{
			name:           "relative schema location resolved against workdir",
			args:           []string{"--schema-location", filepath.Join("schemas", tpl), "manifest.yaml"},
			wantVolumeArgs: []string{"--volume", fmt.Sprintf("%s:/schemas-0:ro", relSchemasDir)},
			wantArgs:       []string{"--schema-location", "/schemas-0/" + tpl, "manifest.yaml"},
		},
		{
			name:           "duplicate schema directories reuse mount",
			args:           []string{"--schema-location", filepath.Join(apiSchemasDir, tpl), "-schema-location", filepath.Join(apiSchemasDir, "{{ .ResourceKind }}.json")},
			wantVolumeArgs: []string{"--volume", fmt.Sprintf("%s:/schemas-0:ro", apiSchemasDir)},
			wantArgs:       []string{"--schema-location", "/schemas-0/" + tpl, "-schema-location", "/schemas-0/{{ .ResourceKind }}.json"},
		},
		{
			name:           "nonexistent local schema directory is not mounted",
			args:           []string{"--schema-location", filepath.Join(apiSchemasDir, "missing", tpl)},
			wantVolumeArgs: nil,
			wantArgs:       []string{"--schema-location", filepath.Join(apiSchemasDir, "missing", tpl)},
		},
		{
			name:           "schema-location after double dash is ignored",
			args:           []string{"--", "--schema-location", filepath.Join(apiSchemasDir, tpl)},
			wantVolumeArgs: nil,
			wantArgs:       []string{"--", "--schema-location", filepath.Join(apiSchemasDir, tpl)},
		},
		{
			name:           "root filesystem template is never mounted",
			args:           []string{"--schema-location", "/" + tpl},
			wantVolumeArgs: nil,
			wantArgs:       []string{"--schema-location", "/" + tpl},
		},
		{
			name:           "plain directory preserves trailing slash",
			args:           []string{"--schema-location", apiSchemasDir + "/"},
			wantVolumeArgs: []string{"--volume", fmt.Sprintf("%s:/schemas-0:ro", apiSchemasDir)},
			wantArgs:       []string{"--schema-location", "/schemas-0/"},
		},
		{
			name:           "single local schema file mounts parent directory",
			args:           []string{"--schema-location", filepath.Join(apiSchemasDir, "custom.json")},
			wantVolumeArgs: []string{"--volume", fmt.Sprintf("%s:/schemas-0:ro", apiSchemasDir)},
			wantArgs:       []string{"--schema-location", "/schemas-0/custom.json"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origArgs := append([]string(nil), tt.args...)
			gotVolumeArgs, gotArgs := kubeconformSchemaLocationMounts(workdir, tt.args)
			assert.Equal(t, tt.wantVolumeArgs, gotVolumeArgs)
			assert.Equal(t, tt.wantArgs, gotArgs)
			assert.Equal(t, origArgs, tt.args, "caller args slice should not be mutated")
		})
	}
}

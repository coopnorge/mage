package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHelmOutputDirMount(t *testing.T) {
	workdir := t.TempDir()
	outDir := t.TempDir()
	outDir2 := t.TempDir()
	relOutDir := filepath.Join(workdir, "rendered")
	require.NoError(t, os.Mkdir(relOutDir, 0o755))

	tests := []struct {
		name           string
		args           []string
		wantVolumeArgs []string
		wantArgs       []string
	}{
		{
			name:           "no output-dir flag",
			args:           []string{"dep", "list", "."},
			wantVolumeArgs: nil,
			wantArgs:       []string{"dep", "list", "."},
		},
		{
			name:           "separate output-dir flag with absolute path",
			args:           []string{"template", "--values", "values.yaml", "--output-dir", outDir, "."},
			wantVolumeArgs: []string{"--volume", fmt.Sprintf("%s:/output", outDir)},
			wantArgs:       []string{"template", "--values", "values.yaml", "--output-dir", "/output", "."},
		},
		{
			name:           "equals output-dir flag with absolute path",
			args:           []string{"template", "--output-dir=" + outDir, "."},
			wantVolumeArgs: []string{"--volume", fmt.Sprintf("%s:/output", outDir)},
			wantArgs:       []string{"template", "--output-dir=/output", "."},
		},
		{
			name:           "relative output-dir resolved against workdir",
			args:           []string{"template", "--output-dir", "rendered", "."},
			wantVolumeArgs: []string{"--volume", fmt.Sprintf("%s:/output", relOutDir)},
			wantArgs:       []string{"template", "--output-dir", "/output", "."},
		},
		{
			name:           "multiple output-dir flags uses last",
			args:           []string{"template", "--output-dir", outDir, "--output-dir", outDir2, "."},
			wantVolumeArgs: []string{"--volume", fmt.Sprintf("%s:/output", outDir2)},
			wantArgs:       []string{"template", "--output-dir", outDir, "--output-dir", "/output", "."},
		},
		{
			name:           "nonexistent output-dir is not mounted",
			args:           []string{"template", "--output-dir", filepath.Join(outDir, "missing"), "."},
			wantVolumeArgs: nil,
			wantArgs:       []string{"template", "--output-dir", filepath.Join(outDir, "missing"), "."},
		},
		{
			name:           "output-dir after double dash is ignored",
			args:           []string{"template", "--", "--output-dir", outDir},
			wantVolumeArgs: nil,
			wantArgs:       []string{"template", "--", "--output-dir", outDir},
		},
		{
			name:           "dangling output-dir flag without value",
			args:           []string{"template", "--output-dir"},
			wantVolumeArgs: nil,
			wantArgs:       []string{"template", "--output-dir"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			origArgs := append([]string(nil), tt.args...)
			gotVolumeArgs, gotArgs := helmOutputDirMount(workdir, tt.args)
			assert.Equal(t, tt.wantVolumeArgs, gotVolumeArgs)
			assert.Equal(t, tt.wantArgs, gotArgs)
			assert.Equal(t, origArgs, tt.args, "caller args slice should not be mutated")
		})
	}
}

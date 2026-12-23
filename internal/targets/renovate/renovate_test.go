package renovate

import (
	"os"
	"testing"

	"github.com/coopnorge/mage/internal/core"
	"github.com/coopnorge/mage/internal/targets/testhelpers"
	"github.com/magefile/mage/sh"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenovateTargets(t *testing.T) {
	tests := []struct {
		name        string
		testProject string
		targets     []string
		wantErr     bool
	}{
		{
			name:        "Renovate Validate should succeed with base workflow and presets",
			testProject: "testdata/success",
			targets:     []string{"goapp:renovateConfig:validate"},
			wantErr:     false,
		},
		{
			name:        "Renovate Validate should fail on invalid JSON5 syntax",
			testProject: "testdata/fail-invalid-syntax",
			targets:     []string{"goapp:renovateConfig:validate"},
			wantErr:     true,
		},
		{
			name:        "Renovate Validate should fail on invalid matchManagers value",
			testProject: "testdata/fail-invalid-manager",
			targets:     []string{"goapp:renovateConfig:validate"},
			wantErr:     true,
		},
		{
			name:        "Renovate Validate should fail in strict mode when config migration is required",
			testProject: "testdata/fail-migration-strict",
			targets:     []string{"goapp:renovateConfig:validate"},
			wantErr:     true,
		},
		{
			name:        "Renovate Validate should succeed when no renovate files exist",
			testProject: "testdata/success-no-renovate-file",
			targets:     []string{"goapp:renovateConfig:validate"},
			wantErr:     false,
		},
	}

	goModuleFactory := testhelpers.CreateGoModuleFactory(t)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, cleanup, err := core.MkdirTemp()
			require.NoError(t, err)
			t.Cleanup(cleanup)
			require.NoError(t, os.Chmod(dir, 0o755))
			err = os.CopyFS(dir, os.DirFS(tt.testProject))
			require.NoError(t, err)
			err = os.CopyFS(dir, os.DirFS("testdata/layout"))
			require.NoError(t, err)

			t.Chdir(dir)

			goModuleFactory(t)

			args := []string{"tool", "mage", "-v"}
			args = append(args, tt.targets...)

			gotErr := sh.RunV("go", args...)
			if tt.wantErr {
				assert.Error(t, gotErr)
			} else {
				assert.NoError(t, gotErr)
			}
		})
	}
}

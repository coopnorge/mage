package pallets_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/coopnorge/mage/internal/k8sschemas"
	"github.com/coopnorge/mage/targets/pallets"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mg.CtxDeps runs each target once per process and caches the result, so only
// one scenario per target can be exercised in-process. Failure paths are
// covered by the subprocess tests in internal/targets/pallets.
func TestValidate(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		schemasDir, err := filepath.Abs("../../internal/targets/pallets/testdata/schemas")
		require.NoError(t, err)
		t.Setenv(k8sschemas.SkipEnv, "false")
		t.Setenv(k8sschemas.DirEnv, schemasDir)
		t.Chdir("../../internal/targets/pallets/testdata/success")
		assert.NoError(t, pallets.Pallets{}.Validate(context.Background()))
	})
}

func TestChanges(t *testing.T) {
	t.Run("changes", func(t *testing.T) {
		t.Setenv("CHANGED_FILES", ".pallet/gitconfig.yaml")
		assert.NoError(t, pallets.Pallets{}.Changes(context.Background()))
	})
}

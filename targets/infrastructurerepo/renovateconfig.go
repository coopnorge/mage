package infrastructurerepo

import (
	"context"

	renovateTargets "github.com/coopnorge/mage/internal/targets/renovate"
	"github.com/magefile/mage/mg"
)

// RenovateConfig is the magefile namespace to group RenovateConfig commands.
type RenovateConfig mg.Namespace

// Validate validates the Renovate configuration.
func (RenovateConfig) Validate(ctx context.Context) error {
	mg.CtxDeps(ctx, renovateTargets.Validate)
	return nil
}

// Changes returns the string true or false depending on whether the current
// branch contains Renovate config or workflow changes compared to main.
func (RenovateConfig) Changes(ctx context.Context) error {
	mg.CtxDeps(ctx, renovateTargets.Changes)
	return nil
}

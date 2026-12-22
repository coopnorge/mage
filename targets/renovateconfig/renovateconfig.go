// Package renovateconfig exposes the RenovateConfig targets as a standalone mage namespace.
//
// Import it in magefiles/magefile.go, without declaring a main function:
//
//	//mage:import
//	_ "github.com/coopnorge/mage/targets/renovateconfig"
//
// Importing this package together with a bundle such as targets/goapp or
// targets/golib results in duplicate target errors, because the bundles define
// the same targets. Alias one of the imports to avoid this:
//
//	//mage:import renovateconfig
//	_ "github.com/coopnorge/mage/targets/renovateconfig"
package renovateconfig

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

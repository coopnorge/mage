package renovate

import (
	"context"
	"fmt"

	"github.com/coopnorge/mage/internal/renovate"
)

// Validate validates the repository's Renovate configuration file(s).
func Validate(ctx context.Context) error {
	return renovate.Validate(ctx)
}

// Changes implements a target that checks if the current branch has Renovate
// config or workflow changes compared to the main branch.
func Changes(_ context.Context) error {
	changes, err := renovate.HasChanges()
	if err != nil {
		return err
	}

	if changes {
		fmt.Println("true")
		return nil
	}
	fmt.Println("false")
	return nil
}

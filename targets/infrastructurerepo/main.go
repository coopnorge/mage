// Package infrastucturerepo implements the [mage targets] for working with Go
// applications.
//
// # Setup
//
// In the root of the repository initialize a new Go modules and import this
// module and mage as as tool.
//
//	go mod init
//	go get github.com/coopnorge/mage@latest
//	go get -tool github.com/magefile/mage
//
// Configure mage in magefiles/magefile.go (goapp is used for the example).
//
//	import (
//		//mage:import
//		_ "github.com/coopnorge/mage/targets/infrastructurerepo"
//	)
//
// In the repository add a GitHub Actions Workflow
//
//		on:
//		  pull_request: {}
//		  push:
//		    branches:
//		      - main
//		jobs:
//		  cicd:
//		    uses: coopnorge/mage/.github/workflows/infrastructurerepo.yaml@main # Use the latest available version
//
//
//	     permissions:
//	       contents: read
//	       pull-requests: write
//	       issues: write
//	       id-token: write
//	       packages: read
//	       checks: read
//		    secrets: inherit
//
// [mage targets]: https://magefile.org/targets/
//
// [import]: https://magefile.org/importing/
package infrastructurerepo

import (
	"context"

	golangTargets "github.com/coopnorge/mage/internal/targets/golang"
	"github.com/magefile/mage/mg"
)

// Build runs all validation steps
func Build(ctx context.Context) error {
	mg.SerialCtxDeps(ctx, Validate)
	return nil
}

// Validate runs validation check on the source code in the repository.
//
// For details see [Terraform.Validate]
func Validate(ctx context.Context) error {
	mg.CtxDeps(ctx, golangTargets.ValidateVersion, Terraform.Validate, PolicyBotConfig.Validate, RenovateConfig.Validate, CatalogInfo.Validate, Pallets.Validate, K8s.Validate)
	return nil
}

// Fix fixes found issues (if it's supported by the linters)
//
// For details see and [Terraform.Fix].
func Fix(ctx context.Context) error {
	mg.CtxDeps(ctx, Terraform.Fix)
	return nil
}

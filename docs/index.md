# Mage CI targets

[Mage](https://magefile.org/) CI targets

Package Documentation: <https://pkg.go.dev/github.com/coopnorge/mage>

## Usage

```shell
go mod init # At the root of the repo
go get github.com/coopnorge/mage
go get -tool github.com/magefile/mage
```

If the repo is using Go 1.23 or lower set the Go `toolchain` to 1.24.0

```gomod title="go.mod"
module github.com/example/example

go 1.23.0

toolchain go1.24.0

require github.com/coopnorge/mage v0.16.7

require (
 github.com/bmatcuk/doublestar/v4 v4.9.1 // indirect
 github.com/magefile/mage v1.15.0 // indirect
)

tool github.com/magefile/mage
```

### Go app

Use the following project structure. See
[helloworld repo](https://github.com/coopnorge/helloworld) for reference and
[Organizing a Go module: Multiple commands](https://go.dev/doc/modules/layout#multiple-commands)
for more information on the topic.

```title="project structure"
helloworld/
├── cmd/
│   ├── helloworld/
│   │   └── main.go
│   └── data-sync/
│       └── main.go
├── internal/
├── go.mod
├── go.sum
magefiles/
└── magefile.go
go.mod
go.sum
...
```

#### Create `magefiles/magefile.go`

Create a `magefiles/magefile.go` file and import the shared mage module and
other relevant targets for the tech stack.

```go title="magefiles/magefile.go"
package main

import (
	//mage:import
	_ "github.com/coopnorge/mage/targets/goapp"
)
```

#### Targets for applications written in Go

- [ ] Go run
- [x] Go build
- [x] Go tests
- [x] Go linting
- [ ] Go mock generation
- [x] Docker image build
- [x] Docker image push
- [x] Terraform CI
- [x] Policy-bot config validation
- [x] Catalog-info validation
- [ ] TechDocs CI
- [ ] Kubernetes CI
- [ ] Security Scanning

### Go module

```go title="magefiles/magefile.go"
package main

import (
	//mage:import
	_ "github.com/coopnorge/mage/targets/golib"
)
```

#### Targets for modules written in Go

- [x] Go tests
- [x] Go linting
- [x] Go code generation
- [ ] Go mock generation
- [x] Policy-bot config validation
- [x] Catalog-info validation
- [ ] TechDocs CI
- [ ] Security Scanning

## Composing your own setup

Instead of a bundle you can import individual namespaces and compose your own
`magefiles/magefile.go`. The following packages are available:

| Package                                             | Targets                                               |
| --------------------------------------------------- | ----------------------------------------------------- |
| `github.com/coopnorge/mage/targets/cataloginfo`     | `catalogInfo:validate`, `catalogInfo:changes`         |
| `github.com/coopnorge/mage/targets/policybotconfig` | `policyBotConfig:validate`, `policyBotConfig:changes` |
| `github.com/coopnorge/mage/targets/pallets`         | `pallets:validate`, `pallets:changes`                 |

```go
package main

import (
	//mage:import
	_ "github.com/coopnorge/mage/targets/cataloginfo"
	//mage:import
	_ "github.com/coopnorge/mage/targets/pallets"
	//mage:import
	_ "github.com/coopnorge/mage/targets/policybotconfig"
)
```

The bundles, such as `goapp` and `golib`, already define these targets.
Importing one of these packages together with a bundle fails with an error like
`"cataloginfo:validate" target has multiple definitions`. Give one of the
imports an alias to avoid this. The aliased targets get the alias as prefix:

```go
	//mage:import golib
	_ "github.com/coopnorge/mage/targets/golib"
	//mage:import
	_ "github.com/coopnorge/mage/targets/cataloginfo"
```

### Validating Pallets in a repository without a bundle

`goapp`, `golib`, `infrastructurerepo` and `terraformmodule` include
`pallets:validate` and `pallets:changes`. A repository that uses none of these,
for example a .NET repository, can still validate its `.pallet` files with a
`magefiles/magefile.go` that only imports the Pallets package:

```go
//go:build mage

package main

import (
	//mage:import
	_ "github.com/coopnorge/mage/targets/pallets"
)
```

The repository also needs a `go.mod` with `github.com/coopnorge/mage` and
`github.com/magefile/mage` as dependencies, for example by running
`go get -tool github.com/magefile/mage`. See `magefiles/magefile.go` in
`coopnorge/services-interfaces` for a working example.

Validation checks the `.yaml` and `.yml` files directly in `.pallet` and fetches
the schemas from `coopnorge/kubernetes-schemas` on GitHub, so it needs network
access. Files in subdirectories of `.pallet` are not checked.

## Run CI

```console
go tool mage <target>
```

## List targets

```console
go tool mage -l
```

## Build binaries

Builds binaries for all commands in the `cmd` directory.

```console
go tool mage go:build
```

## Run in GitHub Actions

Add this job to your GitHub actions workflow

### When using `goapp` as target

```yaml
go-app:
  uses: coopnorge/mage/.github/workflows/goapp.yaml@main
  permissions:
    contents: read
    id-token: write
    packages: write
    pull-requests: write
    checks: read
  secrets: inherit
  with:
    oci-image-base: ${{ vars.PALLET_REGISTRY_URL }}
    push-oci-image: ${{ github.ref == 'refs/heads/main' }}
    workload-identity-provider: ${{ vars.PALLET_WORKLOAD_IDENTITY_PROVIDER }}
    service-account: ${{ vars.PALLET_SERVICE_ACCOUNT }}
    tag-based-diff: true
```

If you didn't create a system through inventory you have to hard-code the
inputs. See [Hard-coded workflow inputs](hard-coded-inputs.md).

```yaml
oci-image-base: europe-docker.pkg.dev/helloworld-shared-0918
push-oci-image: ${{ github.ref == 'refs/heads/main' }}
workload-identity-provider: projects/889992792607/locations/global/workloadIdentityPools/github-actions/providers/github-actions-provider
service-account: gh-ap-helloworld@helloworld-shared-0918.iam.gserviceaccount.com
```

#### Adding assets to images

An app's image can contain additional files, for example web assets, images. To
inject additional files set `GOAPP_ASSETS` environment variable to the directory
containing assets. The assets directory must reflect the app modules structure.

```text
assets
├── app1
│   ├── index.html
│   └── main.js
└── app2
```

- Every app needs a directory. Leave it empty for an app without assets -
  missing directory fails the build instead of shipping an image without its
  assets.
- Mage ignores directories that match no app.

Each of an app's images contains the content of its directory at
`/usr/local/share/<app>` - this path is exported via `GOAPP_ASSETS_DIR`
environmental variable.

To build the images locally:

```console
GOAPP_ASSETS=path/to/assets go tool mage docker:buildImages
```

In GitHub Actions, upload the directory as an artifact from an earlier job and
pass its ID in `assets-artifact-id`. The `goapp` job downloads it before
building the images:

```yaml
web-bundle:
  runs-on: ubuntu-latest
  outputs:
    assets-artifact-id: ${{ steps.upload.outputs.artifact-id }}
  steps:
    - uses: actions/checkout@v7
    # ... build the bundle into build/web
    - run: |
        mkdir -p assets
        mv build/web assets/app1
    - id: upload
      uses: actions/upload-artifact@v7
      with:
        name: app-assets
        path: assets/

go-app:
  needs: web-bundle
  uses: coopnorge/mage/.github/workflows/goapp.yaml@main
  # permissions and secrets as above
  with:
    # inputs as above
    assets-artifact-id: ${{ needs.web-bundle.outputs.assets-artifact-id }}
```

### When using `golib` as target

```yaml
mage:
  uses: coopnorge/mage/.github/workflows/mage.yaml@main
  permissions:
    contents: read
    id-token: write
    packages: read
  secrets: inherit
```

### Datadog code coverage

#### Uploading coverage

`goapp.yaml` and `mage.yaml` upload coverage reports to Datadog on every run
that is not cancelled. The upload authenticates with the `DATADOG_API_KEY`
secret, which is passed on by `secrets: inherit`. The Datadog site defaults to
`datadoghq.eu`; set the `datadog-site` input to use another one. The upload does
not fail the build if it errors.

#### Carrying coverage forward

The workflows upload coverage reports with a
[flag](https://docs.datadoghq.com/code_coverage/flags):

| Workflow     | Flag         |
| ------------ | ------------ |
| `goapp.yaml` | `mage-goapp` |
| `mage.yaml`  | `mage-ci`    |

Datadog merges all coverage reports uploaded for the same commit. If a report is
missing for a commit, for example because the job was cancelled or skipped,
total coverage dips to just the reports that did arrive.
[Carryforward](https://docs.datadoghq.com/code_coverage/carryforward) fixes this
by reusing the latest report from an ancestor commit, but it only works on
reports that have a flag.

To enable it, add a `code-coverage.datadog.yml` to your repository with the flag
of the workflow you use. For `goapp.yaml`:

```yaml
schema-version: v1
flags:
  mage-goapp:
    carryforward: true
```

For `mage.yaml`, use `mage-ci` instead.

If you upload additional coverage reports from your own jobs, such as TypeScript
coverage, flag them as well and add them under `flags:`.

## Catalog info owners

`catalogInfo:validate` requires every System, Component and Resource in
`catalog-info*.yaml` to have the same owner. Each API may have its own owner.
Every owner, including each API owner, must be a GitHub team in `coopnorge`.

## Updating OCI tags after build

You can use renovate to create pull request that update your infrastructure. You
can find docs [here for how to configure renovate][renovate]. Below is an
example from [helloworld][helloworld]. The renovate workflow also needs to run
on tag pushes.

```json5
{
  extends: ["github>coopnorge/github-workflow-renovate"],
}
```

For now you also need a GitHub action job for running renovate. Save this to
`.github/workflows/renovate.yaml`

> make sure update the values to your own repo settings

```yaml
on:
  ## for OCI updates it is important to trigger on tags
  push:
    tags:
      - "v*"
  workflow_dispatch:
    inputs:
      log-level:
        description: "Override default log level"
        required: false
        default: "debug"
        type: string
  schedule:
    # At 07:30 AM and 12:30 PM, every day
    - cron: "30 7,12 * * *"

jobs:
  renovate:
    permissions:
      contents: write
      pull-requests: write
      id-token: write
      issues: write
    uses: coopnorge/github-workflow-renovate/.github/workflows/renovate.yaml@v0
    secrets: inherit
    with:
      config-file: ".github/renovate.json5"
      log-level: ${{ inputs.log-level }}
      gcp-workload-identity-provider: projects/889992792607/locations/global/workloadIdentityPools/github-actions/providers/github-actions-provider
      gcp-service-account: gh-ap-helloworld@helloworld-shared-0918.iam.gserviceaccount.com
```

### Auto merging OCI updates to infrastructure

You can add rules to your `.policy.yml` to automatically merge pull requests
that update your OCI tags in your infrastructure. Here are example rules from
`helloworld`

```yaml
- name: Dev and staging image update update
  requires:
    count: 0
    teams:
      - "coopnorge/engineering"
  options:
    invalidate_on_push: true
    request_review:
      enabled: true
      mode: all-users
    methods:
      github_review: true
      comments: []
  if:
    only_has_contributors_in:
      users:
        - "renovate-coop-norge[bot]"
    only_changed_files:
      paths:
        - "^infrastructure/kubernetes/helm/helloworld/values-dev.yaml*"
        - "^infrastructure/kubernetes/helm/helloworld/values-staging.yaml*"
    has_valid_signatures_by_keys:
      key_ids: ["B5690EEEBB952194"]
- name: Prod image update update
  requires:
    count: 1
    teams:
      - "coopnorge/engineering"
  options:
    invalidate_on_push: true
    request_review:
      enabled: true
      mode: all-users
    methods:
      github_review: true
      comments: []
  if:
    only_has_contributors_in:
      users:
        - "renovate-coop-norge[bot]"
    only_changed_files:
      paths:
        - "^infrastructure/kubernetes/helm/helloworld/values-production.yaml*"
    has_valid_signatures_by_keys:
      key_ids: ["B5690EEEBB952194"]
```

## Troubleshooting

- During build the command `git status --porcelain` returns the error message
  `fatal: detected dubious ownership in repository at '/src'`

  Solution: add these lines to `.gitconfig`

```shell
  [safe]
    directory = *
```

- During the build you get the error message

```shell
  ERROR: failed to build: OCI exporter is not supported for the docker
  driver. Switch to a different driver, or turn on the containerd image store,
  and try again. Learn more at https://docs.docker.com/go/build-exporters/
```

Solution:

```shell
  DOCKER_BUILDKIT=1 docker buildx create --use --driver docker-container
```

[renovate]: https://inventory.internal.coop/docs/default/component/renovate/
[helloworld]: https://github.com/coopnorge/helloworld

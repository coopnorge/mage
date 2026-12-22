package renovate

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeRunner struct {
	called bool
	image  string
	env    map[string]string
	mounts map[string]string
	args   []string
	err    error
}

func (f *fakeRunner) Run(image string, env map[string]string, mounts map[string]string, args ...string) (string, string, error) {
	f.called = true
	f.image = image
	f.env = env
	f.mounts = mounts
	f.args = args
	return "", "", f.err
}

const sampleBaseWorkflow = `
env:
  RENOVATE_IMAGE: ghcr.io/renovatebot/renovate
  RENOVATE_VERSION: 44.239.1
  GITHUB_ORG: coopnorge
jobs:
  renovate:
    steps:
      - name: Forward env
        env:
          RENOVATE_REPOSITORIES: ${{ env.RENOVATE_REPOSITORIES || github.repository }}
          RENOVATE_ONBOARDING: ${{ env.RENOVATE_ONBOARDING || 'false' }}
          RENOVATE_PLATFORM_COMMIT: ${{ env.RENOVATE_PLATFORM_COMMIT || 'enabled' }}
          RENOVATE_DETECT_HOST_RULES_FROM_ENV: ${{ env.RENOVATE_DETECT_HOST_RULES_FROM_ENV || 'true' }}
          RENOVATE_ALLOWED_COMMANDS: '[".*"]'
          RENOVATE_GITHUB_COM_TOKEN: ${{ steps.get_github_token.outputs.token }}
          RENOVATE_DOCKER_DOCKER_IO_PASSWORD: ${{ secrets.DOCKER_HUB_PAT }}
`

func TestParseConsumerWorkflow(t *testing.T) {
	t.Run("default config-file and extra inputs", func(t *testing.T) {
		yamlData := []byte(`
on:
  schedule:
    - cron: "30 7 * * *"
jobs:
  renovate:
    uses: coopnorge/github-workflow-renovate/.github/workflows/renovate.yaml@v0.31.1
    with:
      log-level: debug
      extra-env-vars: |
        RENOVATE_PR_HOURLY_LIMIT=5
        CUSTOM_NON_RENOVATE=ignored
      post-upgrade-command: |
        bash .github/post-update.sh
`)
		wf, err := parseConsumerWorkflow(".github/workflows/renovate.yaml", yamlData)
		require.NoError(t, err)
		require.NotNil(t, wf)
		assert.Equal(t, ".github/workflows/renovate.yaml", wf.WorkflowFile)
		assert.Equal(t, "v0.31.1", wf.Ref)
		assert.Equal(t, ".github/renovate.json5", wf.ConfigFile)
		assert.Equal(t, map[string]string{"RENOVATE_PR_HOURLY_LIMIT": "5"}, wf.ExtraEnvVars)
		assert.Equal(t, "bash .github/post-update.sh\n", wf.PostUpgradeCommand)
	})

	t.Run("custom config-file", func(t *testing.T) {
		yamlData := []byte(`
jobs:
  renovate:
    uses: coopnorge/github-workflow-renovate/.github/workflows/renovate.yaml@v0
    with:
      config-file: "renovate.json"
`)
		wf, err := parseConsumerWorkflow(".github/workflows/renovate.yml", yamlData)
		require.NoError(t, err)
		require.NotNil(t, wf)
		assert.Equal(t, "v0", wf.Ref)
		assert.Equal(t, "renovate.json", wf.ConfigFile)
	})

	t.Run("unrelated workflow returns nil", func(t *testing.T) {
		yamlData := []byte(`
jobs:
  ci:
    uses: coopnorge/mage/.github/workflows/goapp.yaml@v0
`)
		wf, err := parseConsumerWorkflow(".github/workflows/ci.yaml", yamlData)
		require.NoError(t, err)
		assert.Nil(t, wf)
	})
}

func TestParseBaseWorkflow(t *testing.T) {
	cfg, err := parseBaseWorkflow([]byte(sampleBaseWorkflow))
	require.NoError(t, err)
	assert.Equal(t, "ghcr.io/renovatebot/renovate:44.239.1", cfg.Image)
	assert.Equal(t, map[string]string{
		"RENOVATE_ONBOARDING":                 "false",
		"RENOVATE_PLATFORM_COMMIT":            "enabled",
		"RENOVATE_DETECT_HOST_RULES_FROM_ENV": "true",
		"RENOVATE_ALLOWED_COMMANDS":           `[".*"]`,
	}, cfg.Env)
}

func TestExtractBasePresetRefs(t *testing.T) {
	content := `{
  $schema: "https://docs.renovatebot.com/renovate-schema.json",
  // "github>coopnorge/github-workflow-renovate:commented-out.json5",
  /* "github>coopnorge/github-workflow-renovate:block-commented.json5" */
  extends: [
    "github>coopnorge/github-workflow-renovate",
    "github>coopnorge/github-workflow-renovate:go.json5",
    "github>coopnorge/github-workflow-renovate:docker#v0.30.0",
  ],
}`
	refs := extractBasePresetRefs(content)
	assert.Equal(t, []presetRef{
		{Raw: "github>coopnorge/github-workflow-renovate", Preset: "", Ref: ""},
		{Raw: "github>coopnorge/github-workflow-renovate:go.json5", Preset: "go.json5", Ref: ""},
		{Raw: "github>coopnorge/github-workflow-renovate:docker#v0.30.0", Preset: "docker", Ref: "v0.30.0"},
	}, refs)
}

func TestValidateAtWithBaseWorkflowAndPresets(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/coopnorge/github-workflow-renovate/v0.31.1/.github/workflows/renovate.yaml":
			_, err := w.Write([]byte(sampleBaseWorkflow))
			assert.NoError(t, err)
		case "/coopnorge/github-workflow-renovate/v0.31.1/default.json":
			_, err := w.Write([]byte(`{"extends": ["github>coopnorge/github-workflow-renovate:default.json5"]}`))
			assert.NoError(t, err)
		case "/coopnorge/github-workflow-renovate/v0.31.1/default.json5":
			_, err := w.Write([]byte(`{"extends": ["config:recommended", "github>coopnorge/github-workflow-renovate:go.json5"]}`))
			assert.NoError(t, err)
		case "/coopnorge/github-workflow-renovate/v0.31.1/go.json5":
			_, err := w.Write([]byte(`{"packageRules": []}`))
			assert.NoError(t, err)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	t.Run("resolves workflow image, base env, and recursive presets", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".github", "workflows", "renovate.yaml"), []byte(`
jobs:
  renovate:
    uses: coopnorge/github-workflow-renovate/.github/workflows/renovate.yaml@v0.31.1
    with:
      post-upgrade-command: |
        bash .github/post-update.sh
`), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".github", "renovate.json5"), []byte(`{
  extends: ["github>coopnorge/github-workflow-renovate"],
}`), 0o644))

		runner := &fakeRunner{}
		err := validateAt(context.Background(), dir, validatorDeps{
			httpClient: server.Client(),
			rawBaseURL: server.URL,
			runner:     runner,
		})
		require.NoError(t, err)
		assert.True(t, runner.called)
		assert.Equal(t, "ghcr.io/renovatebot/renovate:44.239.1", runner.image)
		assert.Equal(t, `[".*"]`, runner.env["RENOVATE_ALLOWED_COMMANDS"])
		assert.Equal(t, "/base-config/v0.31.1/default.json5", runner.env["RENOVATE_CONFIG_FILE"])
		assert.JSONEq(t, `{"commands":["bash .github/post-update.sh"],"executionMode":"branch"}`, runner.env["RENOVATE_POST_UPGRADE_TASKS"])
		assert.Equal(t, []string{
			"--strict",
			"--no-global",
			"/app/.github/renovate.json5",
			"/base-config/v0.31.1/default.json",
			"/base-config/v0.31.1/default.json5",
			"/base-config/v0.31.1/go.json5",
		}, runner.args)
	})

	t.Run("fails when repo references nonexistent base preset", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".github", "workflows", "renovate.yaml"), []byte(`
jobs:
  renovate:
    uses: coopnorge/github-workflow-renovate/.github/workflows/renovate.yaml@v0.31.1
`), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".github", "renovate.json5"), []byte(`{
  extends: ["github>coopnorge/github-workflow-renovate:does-not-exist.json5"],
}`), 0o644))

		runner := &fakeRunner{}
		err := validateAt(context.Background(), dir, validatorDeps{
			httpClient: server.Client(),
			rawBaseURL: server.URL,
			runner:     runner,
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "does-not-exist.json5")
		assert.False(t, runner.called)
	})

	t.Run("fails when workflow exists but configured config file is missing", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".github", "workflows", "renovate.yaml"), []byte(`
jobs:
  renovate:
    uses: coopnorge/github-workflow-renovate/.github/workflows/renovate.yaml@v0.31.1
`), 0o644))

		runner := &fakeRunner{}
		err := validateAt(context.Background(), dir, validatorDeps{
			httpClient: server.Client(),
			rawBaseURL: server.URL,
			runner:     runner,
		})
		require.Error(t, err)
		assert.Contains(t, err.Error(), ".github/renovate.json5")
		assert.False(t, runner.called)
	})

	t.Run("no-op when neither workflow nor config exists", func(t *testing.T) {
		dir := t.TempDir()
		runner := &fakeRunner{}
		err := validateAt(context.Background(), dir, validatorDeps{
			httpClient: server.Client(),
			rawBaseURL: server.URL,
			runner:     runner,
		})
		require.NoError(t, err)
		assert.False(t, runner.called)
	})

	t.Run("standalone config without workflow uses fallback image", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.MkdirAll(filepath.Join(dir, ".github"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, ".github", "renovate.json5"), []byte(`{
  extends: ["config:recommended"],
}`), 0o644))

		runner := &fakeRunner{}
		err := validateAt(context.Background(), dir, validatorDeps{
			httpClient: server.Client(),
			rawBaseURL: server.URL,
			runner:     runner,
		})
		require.NoError(t, err)
		assert.True(t, runner.called)
		assert.Empty(t, runner.image)
		assert.Equal(t, []string{"--strict", "--no-global", "/app/.github/renovate.json5"}, runner.args)
	})
}

func TestHasChangesAt(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, ".github", "workflows"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".github", "workflows", "renovate.yaml"), []byte(`
jobs:
  renovate:
    uses: coopnorge/github-workflow-renovate/.github/workflows/renovate.yaml@v0.32.0
    with:
      config-file: "custom/renovate.json5"
`), 0o644))

	tests := []struct {
		name         string
		changedFiles string
		want         bool
	}{
		{name: "renovate config changed", changedFiles: ".github/renovate.json5", want: true},
		{name: "custom renovate config changed", changedFiles: "custom/renovate.json5", want: true},
		{name: "renovate workflow changed", changedFiles: ".github/workflows/renovate.yaml", want: true},
		{name: "go.mod changed", changedFiles: "go.mod", want: true},
		{name: "unrelated file changed", changedFiles: "README.md,internal/foo/bar.go", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("CHANGED_FILES", tt.changedFiles)
			got, err := hasChangesAt(dir)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

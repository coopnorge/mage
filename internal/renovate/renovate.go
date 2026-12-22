package renovate

import (
	"context"
	"fmt"
	"log"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/coopnorge/mage/internal/core"
	"github.com/coopnorge/mage/internal/devtool"
	"github.com/coopnorge/mage/internal/git"
	"github.com/coopnorge/mage/internal/github"
)

// defaultConfigLocations lists the standard repository-level Renovate config
// file locations supported by renovate-config-validator.
var defaultConfigLocations = []string{
	".github/renovate.json5",
	".github/renovate.json",
	"renovate.json5",
	"renovate.json",
	".renovaterc",
	".renovaterc.json",
	".renovaterc.json5",
}

type validatorRunner interface {
	Run(image string, env map[string]string, mounts map[string]string, args ...string) (string, string, error)
}

type validatorDeps struct {
	httpClient *http.Client
	rawBaseURL string
	token      string
	runner     validatorRunner
}

func defaultValidatorDeps() validatorDeps {
	return validatorDeps{
		httpClient: &http.Client{Timeout: 30 * time.Second},
		rawBaseURL: defaultRawBaseURL,
		token:      strings.TrimSpace(os.Getenv("GITHUB_TOKEN")),
		runner:     devtool.Renovate{},
	}
}

// Validate validates the repository's Renovate configuration using
// renovate-config-validator --strict. When a workflow referencing
// coopnorge/github-workflow-renovate is present, it resolves the exact Renovate
// image, base global environment variables, and base presets from that workflow
// ref and validates both the repository config and the base presets together.
func Validate(ctx context.Context) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	return validateAt(ctx, cwd, defaultValidatorDeps())
}

func validateAt(ctx context.Context, root string, deps validatorDeps) error {
	wf, err := discoverConsumerWorkflow(root)
	if err != nil {
		return reportValidationError(err)
	}

	configFiles, err := discoverConfigFiles(root, wf)
	if err != nil {
		return reportValidationError(err)
	}
	if len(configFiles) == 0 {
		// No Renovate workflow and no Renovate config files -> nothing to validate.
		return nil
	}

	var (
		image            string
		env              = map[string]string{}
		mounts           = map[string]string{}
		presetFiles      map[string][]byte
		defaultPresetRef = "main"
		presetRepo       = defaultWorkflowRepo
	)

	if wf != nil {
		log.Printf("Using Renovate workflow %s (%s@%s)\n", wf.WorkflowFile, wf.Repo, wf.Ref)
		baseWorkflowBytes, _, err := fetchRawFile(ctx, deps.httpClient, deps.rawBaseURL, deps.token, wf.Repo, wf.Ref, defaultWorkflowPath)
		if err != nil {
			return reportValidationError(fmt.Errorf("failed to fetch base Renovate workflow %s@%s: %w", wf.Repo, wf.Ref, err))
		}
		baseCfg, err := parseBaseWorkflow(baseWorkflowBytes)
		if err != nil {
			return reportValidationError(err)
		}
		image = baseCfg.Image
		maps.Copy(env, baseCfg.Env)
		maps.Copy(env, wf.ExtraEnvVars)

		if wf.PostUpgradeCommand != "" {
			tasksJSON, err := buildPostUpgradeTasksEnv(wf.PostUpgradeCommand)
			if err != nil {
				return reportValidationError(fmt.Errorf("failed to encode post-upgrade-command: %w", err))
			}
			if tasksJSON != "" {
				env["RENOVATE_POST_UPGRADE_TASKS"] = tasksJSON
			}
		}

		defaultPresetRef = wf.Ref
		presetRepo = wf.Repo
	}

	initialRefs, err := collectRepoBasePresetRefs(root, configFiles)
	if err != nil {
		return reportValidationError(err)
	}
	if wf != nil && len(initialRefs) == 0 {
		// Ensure the base config from the referenced workflow ref is still fetched and validated.
		initialRefs = []presetRef{{Raw: "github>" + presetRepo, Ref: defaultPresetRef}}
	}

	var baseContainerPaths []string
	if len(initialRefs) > 0 {
		presetFiles, err = fetchBasePresets(ctx, deps.httpClient, deps.rawBaseURL, deps.token, presetRepo, defaultPresetRef, initialRefs)
		if err != nil {
			return reportValidationError(err)
		}

		baseDir, cleanup, err := writeBasePresetsTempDir(presetFiles)
		if err != nil {
			return reportValidationError(err)
		}
		defer cleanup()

		mounts[baseDir] = "/base-config"

		keys := make([]string, 0, len(presetFiles))
		for rel := range presetFiles {
			keys = append(keys, rel)
		}
		sort.Strings(keys)

		var defaultBaseConfig string
		for _, rel := range keys {
			containerPath := path.Join("/base-config", filepath.ToSlash(rel))
			baseContainerPaths = append(baseContainerPaths, containerPath)
			baseName := path.Base(containerPath)
			if baseName == "default.json5" {
				defaultBaseConfig = containerPath
			} else if baseName == "default.json" && defaultBaseConfig == "" {
				defaultBaseConfig = containerPath
			}
		}
		if defaultBaseConfig != "" {
			env["RENOVATE_CONFIG_FILE"] = defaultBaseConfig
		}
	}

	args := []string{"--strict", "--no-global"}
	for _, cfg := range configFiles {
		args = append(args, path.Join("/app", filepath.ToSlash(cfg)))
	}
	args = append(args, baseContainerPaths...)

	if _, _, err := deps.runner.Run(image, env, mounts, args...); err != nil {
		return reportValidationError(fmt.Errorf("renovate config validation failed: %w", err))
	}
	return nil
}

// HasChanges reports whether the current branch has changes affecting Renovate
// configuration files or Renovate workflows compared to the main branch.
func HasChanges() (bool, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return false, err
	}
	return hasChangesAt(cwd)
}

func hasChangesAt(root string) (bool, error) {
	changedFiles, err := git.DiffToMain()
	if err != nil {
		return false, err
	}

	paths := append([]string(nil), defaultConfigLocations...)
	paths = append(paths,
		".github/workflows/renovate.yaml",
		".github/workflows/renovate.yml",
	)

	wf, err := discoverConsumerWorkflow(root)
	if err != nil {
		return false, err
	}
	if wf != nil {
		paths = append(paths, wf.WorkflowFile, wf.ConfigFile)
	}

	// Always trigger on go.mod/sum and workflows because of CI/workflow updates.
	additionalGlobs := []string{"go.mod", "go.sum", ".github/workflows/*"}
	return core.CompareChangesToPaths(changedFiles, paths, additionalGlobs)
}

func discoverConfigFiles(root string, wf *workflowConfig) ([]string, error) {
	if wf != nil {
		cfgPath := filepath.Join(root, filepath.FromSlash(wf.ConfigFile))
		if _, err := os.Stat(cfgPath); err != nil {
			if os.IsNotExist(err) {
				return nil, fmt.Errorf("configured renovate config file %q (from %s) does not exist", wf.ConfigFile, wf.WorkflowFile)
			}
			return nil, fmt.Errorf("failed to stat renovate config file %q: %w", wf.ConfigFile, err)
		}
		return []string{wf.ConfigFile}, nil
	}

	var found []string
	for _, rel := range defaultConfigLocations {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if _, err := os.Stat(full); err == nil {
			found = append(found, rel)
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("failed to stat %q: %w", rel, err)
		}
	}
	return found, nil
}

func collectRepoBasePresetRefs(root string, configFiles []string) ([]presetRef, error) {
	seen := map[string]bool{}
	var refs []presetRef
	for _, rel := range configFiles {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return nil, fmt.Errorf("failed to read renovate config file %q: %w", rel, err)
		}
		for _, ref := range extractBasePresetRefs(string(data)) {
			if seen[ref.Raw] {
				continue
			}
			seen[ref.Raw] = true
			refs = append(refs, ref)
		}
	}
	return refs, nil
}

func writeBasePresetsTempDir(files map[string][]byte) (string, func(), error) {
	dir, cleanup, err := core.MkdirTemp()
	if err != nil {
		return "", func() {}, err
	}
	// Renovate runs as a non-root container user (UID 12021), so the mounted
	// temporary directory and its files must be world-readable on Linux runners.
	if err := os.Chmod(dir, 0o755); err != nil {
		cleanup()
		return "", func() {}, fmt.Errorf("failed to chmod temp preset dir: %w", err)
	}
	for rel, content := range files {
		target := filepath.Join(dir, filepath.FromSlash(rel))
		parent := filepath.Dir(target)
		if err := os.MkdirAll(parent, 0o755); err != nil {
			cleanup()
			return "", func() {}, fmt.Errorf("failed to create temp preset dir: %w", err)
		}
		if err := os.Chmod(parent, 0o755); err != nil {
			cleanup()
			return "", func() {}, fmt.Errorf("failed to chmod temp preset subdir: %w", err)
		}
		if err := os.WriteFile(target, content, 0o644); err != nil {
			cleanup()
			return "", func() {}, fmt.Errorf("failed to write temp preset %s: %w", rel, err)
		}
	}
	return dir, cleanup, nil
}

func reportValidationError(err error) error {
	github.PrintActionMessage("error", "Renovate config validation failed", err.Error())
	return err
}

// Package k8sschemas resolves local schema and cluster capability paths from
// the internal coopnorge/k8s-schemas repository.
package k8sschemas

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/coopnorge/mage/internal/core"
	"github.com/coopnorge/mage/internal/github"
)

const (
	// DirEnv is the environment variable pointing to a local checkout of
	// coopnorge/k8s-schemas. In CI this is populated by the
	// setup-kubernetes-schemas action.
	DirEnv = "KUBERNETES_SCHEMAS_DIR"

	// SkipEnv is the opt-in environment variable that skips Coop internal
	// Kubernetes schemas and cluster capabilities when set to a truthy boolean
	// value (for example "true" or "1"). This is intended for untrusted or
	// public CI contexts (public repositories and external fork pull requests)
	// where credentials for internal repositories are intentionally withheld.
	SkipEnv = "KUBERNETES_SCHEMAS_SKIP"

	// SubdirAPIPlatform is the subdirectory holding Kubernetes cluster CRD schemas.
	SubdirAPIPlatform = "api-platform"

	// SubdirPallets is the subdirectory holding .pallet configuration schemas.
	SubdirPallets = "pallets"

	// CapabilitiesFilename is the cluster capabilities YAML file at the root of
	// coopnorge/k8s-schemas used for offline `helm template` rendering.
	CapabilitiesFilename = "cluster-capabilities.yaml"

	// SchemaFilenameTemplate is the kubeconform filename template used in
	// coopnorge/k8s-schemas.
	SchemaFilenameTemplate = "{{ .ResourceKind }}{{ .KindSuffix }}.json"
)

var (
	localSyncMu         sync.Mutex
	syncedDirs          = map[string]bool{}
	syncLocalRepo       = defaultSyncLocalRepo
	defaultHTTPSRepoURL = "https://github.com/coopnorge/k8s-schemas.git"
	defaultSSHRepoURL   = "git@github.com:coopnorge/k8s-schemas.git"
)

// Skip reports whether Coop internal Kubernetes schemas should be skipped.
func Skip() bool {
	skip, err := strconv.ParseBool(strings.TrimSpace(os.Getenv(SkipEnv)))
	return err == nil && skip
}

// ResolveLocation returns a kubeconform -schema-location template for subdir
// inside a local checkout of coopnorge/k8s-schemas.
//
// Resolution order:
//  1. If KUBERNETES_SCHEMAS_SKIP is truthy, returns ("", true, nil).
//  2. If KUBERNETES_SCHEMAS_DIR is set, validates <dir>/<subdir> and returns its template.
//  3. In CI without KUBERNETES_SCHEMAS_DIR, returns an error (fail closed).
//  4. Outside CI, clones or refreshes coopnorge/k8s-schemas in the user cache dir.
func ResolveLocation(subdir string) (string, bool, error) {
	cleaned, err := cleanRelativePath(subdir)
	if err != nil {
		return "", false, err
	}
	root, skipped, err := resolveRoot(cleaned)
	if err != nil || skipped {
		return "", skipped, err
	}
	loc, err := schemaLocationForDir(root, cleaned)
	return loc, false, err
}

// ResolveFile returns the absolute path to relPath inside a local checkout of
// coopnorge/k8s-schemas (for example CapabilitiesFilename), using the same
// resolution and skip rules as ResolveLocation.
func ResolveFile(relPath string) (string, bool, error) {
	cleaned, err := cleanRelativePath(relPath)
	if err != nil {
		return "", false, err
	}
	root, skipped, err := resolveRoot(cleaned)
	if err != nil || skipped {
		return "", skipped, err
	}
	fullPath := filepath.Join(root, cleaned)
	info, err := os.Stat(fullPath)
	if err != nil {
		return "", false, fmt.Errorf("kubernetes schemas file %q is not accessible: %w", fullPath, err)
	}
	if info.IsDir() {
		return "", false, fmt.Errorf("kubernetes schemas path %q is a directory, expected a file", fullPath)
	}
	return fullPath, false, nil
}

func cleanRelativePath(rel string) (string, error) {
	cleaned := filepath.Clean(strings.TrimSpace(rel))
	if cleaned == "" || cleaned == "." || !filepath.IsLocal(cleaned) {
		return "", fmt.Errorf("invalid kubernetes schemas relative path %q", rel)
	}
	return cleaned, nil
}

func resolveRoot(requiredRelPath string) (string, bool, error) {
	if Skip() {
		return "", true, nil
	}

	if dir := strings.TrimSpace(os.Getenv(DirEnv)); dir != "" {
		absRoot, err := filepath.Abs(dir)
		if err != nil {
			return "", false, fmt.Errorf("resolving schema directory %q: %w", dir, err)
		}
		return absRoot, false, nil
	}

	if github.InCI() {
		return "", false, fmt.Errorf(
			"%s is not set in CI; ensure the workflow runs setup-kubernetes-schemas (with secrets: inherit on private/internal repos) or sets %s=true on public repos and external fork pull requests",
			DirEnv, SkipEnv,
		)
	}

	cacheDir, err := localCacheDir()
	if err != nil {
		return "", false, err
	}
	if err := ensureLocalRepoSynced(cacheDir, requiredRelPath); err != nil {
		return "", false, err
	}
	return cacheDir, false, nil
}

func schemaLocationForDir(absRoot, subdir string) (string, error) {
	subPath := filepath.Join(absRoot, subdir)
	info, err := os.Stat(subPath)
	if err != nil {
		return "", fmt.Errorf("kubernetes schemas directory %q is not accessible: %w", subPath, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("kubernetes schemas path %q is not a directory", subPath)
	}
	return filepath.Join(subPath, SchemaFilenameTemplate), nil
}

func localCacheDir() (string, error) {
	base, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(base) == "" {
		base = os.TempDir()
	}
	return filepath.Join(base, "coop-mage", "k8s-schemas"), nil
}

func ensureLocalRepoSynced(cacheDir, requiredRelPath string) error {
	localSyncMu.Lock()
	defer localSyncMu.Unlock()

	if syncedDirs[cacheDir] {
		return nil
	}
	if err := syncLocalRepo(cacheDir, requiredRelPath); err != nil {
		return err
	}
	syncedDirs[cacheDir] = true
	return nil
}

func defaultSyncLocalRepo(cacheDir, requiredRelPath string) (err error) {
	unlock, lockErr := acquireCacheLock(cacheDir)
	if lockErr != nil {
		return fmt.Errorf("locking kubernetes-schemas cache %s: %w", cacheDir, lockErr)
	}
	defer func() {
		if unlockErr := unlock(); unlockErr != nil {
			err = errors.Join(err, fmt.Errorf("unlocking kubernetes-schemas cache %s: %w", cacheDir, unlockErr))
		}
	}()

	gitEnv := map[string]string{
		"GIT_TERMINAL_PROMPT": "0",
	}

	if core.DirExists(filepath.Join(cacheDir, ".git")) {
		if err := refreshLocalRepo(gitEnv, cacheDir); err != nil {
			if core.FileExists(filepath.Join(cacheDir, requiredRelPath)) {
				fmt.Printf("WARNING: unable to refresh cached kubernetes-schemas at %s (using cached copy): %v\n", cacheDir, err)
				return nil
			}
			return fmt.Errorf("failed to refresh cached kubernetes-schemas at %s: %w", cacheDir, err)
		}
		return nil
	}

	stageParent, err := os.MkdirTemp(filepath.Dir(cacheDir), ".k8s-schemas-clone-*")
	if err != nil {
		return fmt.Errorf("creating kubernetes-schemas staging directory: %w", err)
	}
	defer func() {
		if removeErr := os.RemoveAll(stageParent); removeErr != nil {
			fmt.Printf("WARNING: unable to clean kubernetes-schemas staging directory %s: %v\n", stageParent, removeErr)
		}
	}()

	stageRepo := filepath.Join(stageParent, "repo")
	httpsErr := cloneRepo(gitEnv, defaultHTTPSRepoURL, stageRepo)
	if httpsErr != nil {
		if err := os.RemoveAll(stageRepo); err != nil {
			return fmt.Errorf("cleaning kubernetes-schemas staging directory %s after failed HTTPS clone: %w", stageRepo, err)
		}
		sshErr := cloneRepo(gitEnv, defaultSSHRepoURL, stageRepo)
		if sshErr != nil {
			return fmt.Errorf(
				"failed to clone coopnorge/k8s-schemas (tried HTTPS and SSH); authenticate with GitHub (gh auth login or SSH key) or set %s to a local checkout: https error: %w; ssh error: %w",
				DirEnv, httpsErr, sshErr,
			)
		}
	}

	// Remove any non-git leftover at cacheDir (for example an empty directory)
	// before atomically publishing the completed clone.
	if err := os.RemoveAll(cacheDir); err != nil {
		return fmt.Errorf("cleaning kubernetes-schemas cache directory %s: %w", cacheDir, err)
	}
	if err := os.Rename(stageRepo, cacheDir); err != nil {
		return fmt.Errorf("publishing kubernetes-schemas cache directory %s: %w", cacheDir, err)
	}
	return nil
}

func cloneRepo(env map[string]string, repoURL, dest string) error {
	var stdout, stderr bytes.Buffer
	_, err := core.Exec(env, &stdout, &stderr, "git", "clone", "--depth", "1", "--branch", "main", "--single-branch", repoURL, dest)
	if err != nil {
		return formatGitError(err, &stdout, &stderr)
	}
	return nil
}

func refreshLocalRepo(env map[string]string, repoDir string) error {
	var stdout, stderr bytes.Buffer
	if _, err := core.Exec(env, &stdout, &stderr, "git", "-C", repoDir, "fetch", "--depth", "1", "origin", "main"); err != nil {
		return formatGitError(err, &stdout, &stderr)
	}
	headSHA, headErr := gitRevParse(env, repoDir, "HEAD")
	fetchSHA, fetchErr := gitRevParse(env, repoDir, "FETCH_HEAD")
	if headErr == nil && fetchErr == nil && headSHA != "" && headSHA == fetchSHA {
		return nil
	}
	stdout.Reset()
	stderr.Reset()
	if _, err := core.Exec(env, &stdout, &stderr, "git", "-C", repoDir, "reset", "--hard", "FETCH_HEAD"); err != nil {
		return formatGitError(err, &stdout, &stderr)
	}
	return nil
}

func gitRevParse(env map[string]string, repoDir, rev string) (string, error) {
	var stdout, stderr bytes.Buffer
	if _, err := core.Exec(env, &stdout, &stderr, "git", "-C", repoDir, "rev-parse", rev); err != nil {
		return "", formatGitError(err, &stdout, &stderr)
	}
	return strings.TrimSpace(stdout.String()), nil
}

func formatGitError(err error, stdout, stderr *bytes.Buffer) error {
	detail := strings.TrimSpace(stderr.String())
	if detail == "" {
		detail = strings.TrimSpace(stdout.String())
	}
	if detail == "" {
		return err
	}
	return fmt.Errorf("%w (%s)", err, detail)
}

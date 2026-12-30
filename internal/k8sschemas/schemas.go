// Package k8sschemas resolves local schema locations from the
// coopnorge/k8s-schemas repository for kubeconform validation.
package k8sschemas

import (
	"bytes"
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
	// Kubernetes schemas when set to a truthy boolean value (for example
	// "true" or "1"). This is intended for untrusted or public CI contexts
	// (public repositories and external fork pull requests) where credentials
	// for internal repositories are intentionally withheld.
	SkipEnv = "KUBERNETES_SCHEMAS_SKIP"

	// SubdirAPIPlatform is the subdirectory holding Kubernetes cluster CRD schemas.
	SubdirAPIPlatform = "api-platform"

	// SubdirPallets is the subdirectory holding .pallet configuration schemas.
	SubdirPallets = "pallets"

	// SchemaFilenameTemplate is the kubeconform filename template used in
	// coopnorge/k8s-schemas.
	SchemaFilenameTemplate = "{{ .ResourceKind }}{{ .KindSuffix }}.json"

	defaultHTTPSRepoURL = "https://github.com/coopnorge/k8s-schemas.git"
	defaultSSHRepoURL   = "git@github.com:coopnorge/k8s-schemas.git"
)

var (
	localSyncMu   sync.Mutex
	syncedDirs    = map[string]bool{}
	syncLocalRepo = defaultSyncLocalRepo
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
	if Skip() {
		return "", true, nil
	}

	if dir := strings.TrimSpace(os.Getenv(DirEnv)); dir != "" {
		loc, err := schemaLocationForDir(dir, subdir)
		return loc, false, err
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
	if err := ensureLocalRepoSynced(cacheDir, subdir); err != nil {
		return "", false, err
	}

	loc, err := schemaLocationForDir(cacheDir, subdir)
	return loc, false, err
}

func schemaLocationForDir(rootDir, subdir string) (string, error) {
	absRoot, err := filepath.Abs(rootDir)
	if err != nil {
		return "", fmt.Errorf("resolving schema directory %q: %w", rootDir, err)
	}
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

func ensureLocalRepoSynced(cacheDir, subdir string) error {
	localSyncMu.Lock()
	defer localSyncMu.Unlock()

	if syncedDirs[cacheDir] {
		return nil
	}
	if err := syncLocalRepo(cacheDir, subdir); err != nil {
		return err
	}
	syncedDirs[cacheDir] = true
	return nil
}

func defaultSyncLocalRepo(cacheDir, subdir string) error {
	gitEnv := map[string]string{
		"GIT_TERMINAL_PROMPT": "0",
	}

	if core.DirExists(filepath.Join(cacheDir, ".git")) {
		if err := refreshLocalRepo(gitEnv, cacheDir); err != nil {
			if core.DirExists(filepath.Join(cacheDir, subdir)) {
				fmt.Printf("WARNING: unable to refresh cached kubernetes-schemas at %s (using cached copy): %v\n", cacheDir, err)
				return nil
			}
			return fmt.Errorf("failed to refresh cached kubernetes-schemas at %s: %w", cacheDir, err)
		}
		return nil
	}

	if err := os.MkdirAll(filepath.Dir(cacheDir), 0o755); err != nil {
		return fmt.Errorf("creating kubernetes-schemas cache parent directory: %w", err)
	}
	if err := os.RemoveAll(cacheDir); err != nil {
		return fmt.Errorf("cleaning kubernetes-schemas cache directory %s: %w", cacheDir, err)
	}

	httpsErr := cloneRepo(gitEnv, defaultHTTPSRepoURL, cacheDir)
	if httpsErr == nil {
		return nil
	}

	if err := os.RemoveAll(cacheDir); err != nil {
		return fmt.Errorf("cleaning kubernetes-schemas cache directory %s after failed HTTPS clone: %w", cacheDir, err)
	}
	sshErr := cloneRepo(gitEnv, defaultSSHRepoURL, cacheDir)
	if sshErr == nil {
		return nil
	}

	return fmt.Errorf(
		"failed to clone coopnorge/k8s-schemas (tried HTTPS and SSH); authenticate with GitHub (gh auth login or SSH key) or set %s to a local checkout: https error: %w; ssh error: %w",
		DirEnv, httpsErr, sshErr,
	)
}

func cloneRepo(env map[string]string, repoURL, dest string) error {
	var stdout, stderr bytes.Buffer
	_, err := core.Exec(env, &stdout, &stderr, "git", "clone", "--depth", "1", "--branch", "main", "--single-branch", repoURL, dest)
	if err != nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

func refreshLocalRepo(env map[string]string, repoDir string) error {
	var stdout, stderr bytes.Buffer
	if _, err := core.Exec(env, &stdout, &stderr, "git", "-C", repoDir, "fetch", "--depth", "1", "origin", "main"); err != nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	stdout.Reset()
	stderr.Reset()
	if _, err := core.Exec(env, &stdout, &stderr, "git", "-C", repoDir, "reset", "--hard", "FETCH_HEAD"); err != nil {
		return fmt.Errorf("%w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

package k8sschemas

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSkip(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  bool
	}{
		{name: "unset or empty", value: "", want: false},
		{name: "false", value: "false", want: false},
		{name: "zero", value: "0", want: false},
		{name: "invalid", value: "not-a-bool", want: false},
		{name: "true", value: "true", want: true},
		{name: "one", value: "1", want: true},
		{name: "TRUE with spaces", value: " TRUE ", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(SkipEnv, tt.value)
			assert.Equal(t, tt.want, Skip())
		})
	}
}

func TestResolveLocation(t *testing.T) {
	t.Run("returns skipped when skip env is enabled", func(t *testing.T) {
		t.Setenv(SkipEnv, "true")
		t.Setenv(DirEnv, "")
		t.Setenv("CI", "true")

		loc, skipped, err := ResolveLocation(SubdirAPIPlatform)
		require.NoError(t, err)
		assert.True(t, skipped)
		assert.Empty(t, loc)
	})

	t.Run("uses KUBERNETES_SCHEMAS_DIR when set", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(root, SubdirAPIPlatform), 0o755))
		t.Setenv(SkipEnv, "")
		t.Setenv(DirEnv, root)
		t.Setenv("CI", "true")

		loc, skipped, err := ResolveLocation(SubdirAPIPlatform)
		require.NoError(t, err)
		assert.False(t, skipped)
		assert.Equal(t, filepath.Join(root, SubdirAPIPlatform, SchemaFilenameTemplate), loc)
	})

	t.Run("errors when KUBERNETES_SCHEMAS_DIR subdir does not exist", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv(SkipEnv, "")
		t.Setenv(DirEnv, root)

		_, skipped, err := ResolveLocation(SubdirPallets)
		require.Error(t, err)
		assert.False(t, skipped)
		assert.Contains(t, err.Error(), "not accessible")
	})

	t.Run("errors when KUBERNETES_SCHEMAS_DIR subdir is a file", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(root, SubdirPallets), []byte("nope"), 0o600))
		t.Setenv(SkipEnv, "")
		t.Setenv(DirEnv, root)

		_, skipped, err := ResolveLocation(SubdirPallets)
		require.Error(t, err)
		assert.False(t, skipped)
		assert.Contains(t, err.Error(), "not a directory")
	})

	t.Run("fails closed in CI when KUBERNETES_SCHEMAS_DIR is unset", func(t *testing.T) {
		t.Setenv(SkipEnv, "")
		t.Setenv(DirEnv, "")
		t.Setenv("CI", "true")

		_, skipped, err := ResolveLocation(SubdirAPIPlatform)
		require.Error(t, err)
		assert.False(t, skipped)
		assert.Contains(t, err.Error(), DirEnv)
		assert.Contains(t, err.Error(), SkipEnv)
	})

	t.Run("syncs local cache once outside CI", func(t *testing.T) {
		t.Setenv(SkipEnv, "")
		t.Setenv(DirEnv, "")
		t.Setenv("XDG_CACHE_HOME", t.TempDir())
		t.Setenv("HOME", t.TempDir())
		if origCI, ok := os.LookupEnv("CI"); ok {
			require.NoError(t, os.Unsetenv("CI"))
			t.Cleanup(func() {
				require.NoError(t, os.Setenv("CI", origCI))
			})
		}

		origSync := syncLocalRepo
		localSyncMu.Lock()
		syncedDirs = map[string]bool{}
		localSyncMu.Unlock()
		t.Cleanup(func() {
			syncLocalRepo = origSync
			localSyncMu.Lock()
			syncedDirs = map[string]bool{}
			localSyncMu.Unlock()
		})

		calls := 0
		syncLocalRepo = func(cacheDir, subdir string) error {
			calls++
			return os.MkdirAll(filepath.Join(cacheDir, subdir), 0o755)
		}

		loc1, skipped1, err := ResolveLocation(SubdirPallets)
		require.NoError(t, err)
		assert.False(t, skipped1)
		assert.Contains(t, loc1, filepath.Join("coop-mage", "k8s-schemas", SubdirPallets, SchemaFilenameTemplate))

		loc2, skipped2, err := ResolveLocation(SubdirPallets)
		require.NoError(t, err)
		assert.False(t, skipped2)
		assert.Equal(t, loc1, loc2)
		assert.Equal(t, 1, calls)
	})

	t.Run("propagates local sync error outside CI", func(t *testing.T) {
		t.Setenv(SkipEnv, "")
		t.Setenv(DirEnv, "")
		t.Setenv("XDG_CACHE_HOME", t.TempDir())
		t.Setenv("HOME", t.TempDir())
		if origCI, ok := os.LookupEnv("CI"); ok {
			require.NoError(t, os.Unsetenv("CI"))
			t.Cleanup(func() {
				require.NoError(t, os.Setenv("CI", origCI))
			})
		}

		origSync := syncLocalRepo
		localSyncMu.Lock()
		syncedDirs = map[string]bool{}
		localSyncMu.Unlock()
		t.Cleanup(func() {
			syncLocalRepo = origSync
			localSyncMu.Lock()
			syncedDirs = map[string]bool{}
			localSyncMu.Unlock()
		})

		syncLocalRepo = func(_, _ string) error {
			return errors.New("boom")
		}

		_, _, err := ResolveLocation(SubdirAPIPlatform)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "boom")
	})
}

func TestResolveFile(t *testing.T) {
	t.Run("returns skipped when skip env is enabled", func(t *testing.T) {
		t.Setenv(SkipEnv, "true")
		t.Setenv(DirEnv, "")
		t.Setenv("CI", "true")

		filePath, skipped, err := ResolveFile(CapabilitiesFilename)
		require.NoError(t, err)
		assert.True(t, skipped)
		assert.Empty(t, filePath)
	})

	t.Run("resolves file inside KUBERNETES_SCHEMAS_DIR", func(t *testing.T) {
		root := t.TempDir()
		wantPath := filepath.Join(root, CapabilitiesFilename)
		require.NoError(t, os.WriteFile(wantPath, []byte("baseline:\n  kubeVersion: v1.36.0\n"), 0o600))
		t.Setenv(SkipEnv, "")
		t.Setenv(DirEnv, root)
		t.Setenv("CI", "true")

		filePath, skipped, err := ResolveFile(CapabilitiesFilename)
		require.NoError(t, err)
		assert.False(t, skipped)
		assert.Equal(t, wantPath, filePath)
	})

	t.Run("errors when file does not exist", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv(SkipEnv, "")
		t.Setenv(DirEnv, root)

		_, skipped, err := ResolveFile(CapabilitiesFilename)
		require.Error(t, err)
		assert.False(t, skipped)
		assert.Contains(t, err.Error(), "not accessible")
	})

	t.Run("errors when target is a directory", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(root, CapabilitiesFilename), 0o755))
		t.Setenv(SkipEnv, "")
		t.Setenv(DirEnv, root)

		_, skipped, err := ResolveFile(CapabilitiesFilename)
		require.Error(t, err)
		assert.False(t, skipped)
		assert.Contains(t, err.Error(), "is a directory")
	})

	t.Run("rejects empty and escaping paths", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv(SkipEnv, "")
		t.Setenv(DirEnv, root)

		for _, bad := range []string{"", " ", ".", "../outside", "/etc/passwd"} {
			_, _, err := ResolveLocation(bad)
			require.Error(t, err, "ResolveLocation(%q)", bad)
			assert.Contains(t, err.Error(), "invalid kubernetes schemas relative path")

			_, _, err = ResolveFile(bad)
			require.Error(t, err, "ResolveFile(%q)", bad)
			assert.Contains(t, err.Error(), "invalid kubernetes schemas relative path")
		}
	})
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=/dev/null",
	)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "git %v failed: %s", args, string(out))
}

func TestDefaultSyncLocalRepo(t *testing.T) {
	// Set up a local bare git repo with a `main` branch.
	tmpDir := t.TempDir()
	remoteDir := filepath.Join(tmpDir, "remote.git")
	workDir := filepath.Join(tmpDir, "work")
	require.NoError(t, os.MkdirAll(remoteDir, 0o755))
	require.NoError(t, os.MkdirAll(workDir, 0o755))

	runGit(t, remoteDir, "init", "--bare", "--initial-branch=main")
	runGit(t, workDir, "init", "--initial-branch=main")
	runGit(t, workDir, "remote", "add", "origin", remoteDir)

	require.NoError(t, os.MkdirAll(filepath.Join(workDir, SubdirPallets), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(workDir, SubdirPallets, "v1.json"), []byte("{}\n"), 0o600))
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-m", "initial")
	runGit(t, workDir, "push", "-u", "origin", "main")

	origHTTPS := defaultHTTPSRepoURL
	origSSH := defaultSSHRepoURL
	t.Cleanup(func() {
		defaultHTTPSRepoURL = origHTTPS
		defaultSSHRepoURL = origSSH
	})

	// Fallback from failed first URL to second URL succeeds.
	cacheDir := filepath.Join(tmpDir, "cache", "k8s-schemas")
	defaultHTTPSRepoURL = filepath.Join(tmpDir, "nonexistent.git")
	defaultSSHRepoURL = remoteDir
	require.NoError(t, defaultSyncLocalRepo(cacheDir, SubdirPallets))
	assert.FileExists(t, filepath.Join(cacheDir, SubdirPallets, "v1.json"))

	// Commit a new file upstream and verify refresh pulls it in.
	require.NoError(t, os.WriteFile(filepath.Join(workDir, CapabilitiesFilename), []byte("baseline:\n  kubeVersion: v1.36.6-gke.1146000\n"), 0o600))
	runGit(t, workDir, "add", ".")
	runGit(t, workDir, "commit", "-m", "add capabilities")
	runGit(t, workDir, "push", "origin", "main")

	require.NoError(t, defaultSyncLocalRepo(cacheDir, CapabilitiesFilename))
	assert.FileExists(t, filepath.Join(cacheDir, CapabilitiesFilename))

	// Break remote to simulate offline mode: existing cached path succeeds with warning,
	// missing required path returns an error.
	require.NoError(t, os.RemoveAll(remoteDir))
	require.NoError(t, defaultSyncLocalRepo(cacheDir, CapabilitiesFilename))

	err := defaultSyncLocalRepo(cacheDir, SubdirAPIPlatform)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to refresh cached kubernetes-schemas")

	// When both clone URLs fail, cacheDir is cleaned up.
	failedCacheDir := filepath.Join(tmpDir, "failed-cache", "k8s-schemas")
	defaultHTTPSRepoURL = filepath.Join(tmpDir, "missing-https.git")
	defaultSSHRepoURL = filepath.Join(tmpDir, "missing-ssh.git")
	err = defaultSyncLocalRepo(failedCacheDir, SubdirPallets)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to clone coopnorge/k8s-schemas")
	_, statErr := os.Stat(failedCacheDir)
	assert.True(t, errors.Is(statErr, os.ErrNotExist))
}

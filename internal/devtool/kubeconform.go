package devtool

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/coopnorge/mage/internal/core"
	"github.com/hashicorp/go-version"
	"github.com/magefile/mage/sh"
)

// KubeConform holds the devtool for kubeconform
type KubeConform struct{}

// Run runs the kubeconform devtool
func (kf KubeConform) Run(env map[string]string, workdir string, args ...string) (string, string, error) {
	if val, found := os.LookupEnv("KUBECONFORM_IN_DOCKER"); found && val == "1" {
		return kf.runInDocker(env, workdir, args...)
	}
	if !isCommandAvailable("kubeconform") {
		fmt.Println("kubeconform binary not found. Use 'brew install kubeconform' to install. Falling back to running the docker version")
		return kf.runInDocker(env, workdir, args...)
	}

	err := kf.versionOK()
	if err != nil {
		fmt.Printf("kubeconform does not meet version constraints. Falling back to docker version\n error: %s\n", err)
		return kf.runInDocker(env, workdir, args...)
	}

	fmt.Println("Using native kubeconform")
	return kf.runNative(env, workdir, args...)
}

func (kf KubeConform) versionOK() error {
	devtoolData, err := getTool(ToolsDockerfile, "kubeconform")
	if err != nil {
		return err
	}
	out, err := sh.Output("kubeconform", "-v")
	if err != nil {
		return err
	}
	current, err := version.NewVersion(out)
	if err != nil {
		return err
	}
	devtool, err := version.NewVersion(devtoolData.version)
	if err != nil {
		return err
	}
	return versionInRange(devtool, current, 1)
}

func (kf KubeConform) runNative(env map[string]string, workdir string, args ...string) (string, string, error) {
	outs := setupStdOutErr(true)
	_, err := core.ExecAt(env, outs.StdOut, outs.StdErr, workdir, "kubeconform", kf.addDefautsArgs(args...)...)

	return outs.printOut(), outs.printErr(), err
}

// runInDocker runs kubeconform inside the pinned OCI image, mounting workdir
// at /app and any local -schema-location / --schema-location directories read-only.
func (kf KubeConform) runInDocker(env map[string]string, workdir string, args ...string) (string, string, error) {
	devtool, err := getTool(ToolsDockerfile, "kubeconform")
	if err != nil {
		return "", "", err
	}

	absWorkdir, err := filepath.Abs(workdir)
	if err != nil {
		return "", "", err
	}

	kfArgs := kf.addDefautsArgs(args...)
	schemaMountArgs, kfArgs := kubeconformSchemaLocationMounts(absWorkdir, kfArgs)

	dockerArgs := []string{
		"--volume", fmt.Sprintf("%s:/app", absWorkdir), // Mount the source code
		"--workdir", "/app", // set workdir to where we want to run
	}
	dockerArgs = append(dockerArgs, schemaMountArgs...)

	if env == nil {
		env = map[string]string{}
	}
	for k, v := range env {
		dockerArgs = append(dockerArgs, "--env", fmt.Sprintf("%s=%s", k, v))
	}

	runArgs := []string{
		"run",
		"--rm",
	}
	runArgs = append(runArgs, dockerArgs...)
	runArgs = append(runArgs, devtool.image)
	runArgs = append(runArgs, kfArgs...)

	outs := setupStdOutErr(true)
	_, err = core.Exec(env, outs.StdOut, outs.StdErr, "docker", runArgs...)

	return outs.printOut(), outs.printErr(), err
}

// kubeconformSchemaLocationMounts scans args for local -schema-location and
// --schema-location paths, mounts their base directories read-only into the
// container at /schemas-<n>, and rewrites the flags to point at the mounted
// container paths. Remote URLs and "default" are left unchanged.
func kubeconformSchemaLocationMounts(workdir string, args []string) ([]string, []string) {
	rewritten := slices.Clone(args)
	var volumeArgs []string
	mounted := map[string]string{}

	mountFor := func(raw string) (string, bool) {
		if raw == "" || raw == "default" || strings.Contains(raw, "://") {
			return raw, false
		}

		hostDir, suffix := splitSchemaLocation(workdir, raw)
		if filepath.Dir(hostDir) == hostDir {
			// Never bind-mount the host filesystem root into the container.
			return raw, false
		}
		info, err := os.Stat(hostDir)
		if err != nil || !info.IsDir() {
			return raw, false
		}

		containerDir, ok := mounted[hostDir]
		if !ok {
			containerDir = fmt.Sprintf("/schemas-%d", len(mounted))
			mounted[hostDir] = containerDir
			volumeArgs = append(volumeArgs, "--volume", fmt.Sprintf("%s:%s:ro", hostDir, containerDir))
		}
		if suffix == "" {
			if strings.HasSuffix(raw, "/") || strings.HasSuffix(raw, "\\") {
				return containerDir + "/", true
			}
			return containerDir, true
		}
		return path.Join(containerDir, filepath.ToSlash(suffix)), true
	}

	for i := 0; i < len(rewritten); i++ {
		arg := rewritten[i]
		if arg == "--" {
			break
		}
		switch {
		case (arg == "-schema-location" || arg == "--schema-location") && i+1 < len(rewritten):
			if updated, ok := mountFor(rewritten[i+1]); ok {
				rewritten[i+1] = updated
			}
			i++
		case strings.HasPrefix(arg, "-schema-location="):
			val := strings.TrimPrefix(arg, "-schema-location=")
			if updated, ok := mountFor(val); ok {
				rewritten[i] = "-schema-location=" + updated
			}
		case strings.HasPrefix(arg, "--schema-location="):
			val := strings.TrimPrefix(arg, "--schema-location=")
			if updated, ok := mountFor(val); ok {
				rewritten[i] = "--schema-location=" + updated
			}
		}
	}

	return volumeArgs, rewritten
}

func splitSchemaLocation(workdir, raw string) (string, string) {
	if idx := strings.Index(raw, "{{"); idx >= 0 {
		prefix := raw[:idx]
		lastSep := strings.LastIndexAny(prefix, "/\\")
		var hostDir, suffix string
		switch {
		case lastSep > 0:
			hostDir = raw[:lastSep]
			suffix = raw[lastSep+1:]
		case lastSep == 0:
			hostDir = "/"
			suffix = raw[1:]
		default:
			hostDir = "."
			suffix = raw
		}
		if !filepath.IsAbs(hostDir) {
			hostDir = filepath.Join(workdir, hostDir)
		}
		return filepath.Clean(hostDir), suffix
	}

	resolved := raw
	if !filepath.IsAbs(resolved) {
		resolved = filepath.Join(workdir, resolved)
	}
	resolved = filepath.Clean(resolved)
	if info, err := os.Stat(resolved); err == nil && info.IsDir() {
		return resolved, ""
	}
	return filepath.Dir(resolved), filepath.Base(resolved)
}

func (kf KubeConform) addDefautsArgs(args ...string) []string {
	return append([]string{"--output", "pretty", "--strict", "--verbose"}, args...)
}

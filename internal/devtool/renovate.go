package devtool

import (
	"fmt"
	"os"
	"sort"

	"github.com/coopnorge/mage/internal/core"
)

// Renovate holds the devtool for renovate-config-validator.
type Renovate struct{}

// Run executes renovate-config-validator in Docker using the provided image
// (or the fallback renovate image from tools.Dockerfile when image is empty).
// The current working directory is mounted read-only at /app, and any extra
// host-to-container paths in mounts are mounted read-only as well.
func (r Renovate) Run(image string, env map[string]string, mounts map[string]string, args ...string) (string, string, error) {
	if image == "" {
		tool, err := getTool(ToolsDockerfile, "renovate")
		if err != nil {
			return "", "", err
		}
		image = tool.image
	}

	cwd, err := os.Getwd()
	if err != nil {
		return "", "", err
	}

	runArgs := []string{
		"run",
		"--rm",
		"--volume", fmt.Sprintf("%s:/app:ro", cwd),
		"--workdir", "/app",
	}

	mountKeys := make([]string, 0, len(mounts))
	for hostPath := range mounts {
		mountKeys = append(mountKeys, hostPath)
	}
	sort.Strings(mountKeys)
	for _, hostPath := range mountKeys {
		runArgs = append(runArgs, "--volume", fmt.Sprintf("%s:%s:ro", hostPath, mounts[hostPath]))
	}

	envKeys := make([]string, 0, len(env))
	for k := range env {
		envKeys = append(envKeys, k)
	}
	sort.Strings(envKeys)
	for _, k := range envKeys {
		runArgs = append(runArgs, "--env", fmt.Sprintf("%s=%s", k, env[k]))
	}

	runArgs = append(runArgs, image, "renovate-config-validator")
	runArgs = append(runArgs, args...)

	outs := setupStdOutErr(true)
	_, err = core.Exec(nil, outs.StdOut, outs.StdErr, "docker", runArgs...)
	return outs.printOut(), outs.printErr(), err
}

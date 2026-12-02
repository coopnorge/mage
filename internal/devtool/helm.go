package devtool

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/coopnorge/mage/internal/core"
	"github.com/hashicorp/go-version"
	"github.com/magefile/mage/sh"
)

const helmDockerOutputDir = "/output"

// Helm holds the devtool for helm
type Helm struct{}

// Run runs the helm devtool. It returns stdout, stderr and error. If verbose
// is enable on mage it will also stream stdout to the console
func (helm Helm) Run(env map[string]string, workdir string, args ...string) (string, string, error) {
	if val, found := os.LookupEnv("HELM_IN_DOCKER"); found && val == "1" {
		return helm.runInDocker(env, workdir, args...)
	}
	if !isCommandAvailable("helm") {
		fmt.Println("helm binary not found. Use 'brew install helm' to install. Falling back to running the docker version")
		return helm.runInDocker(env, workdir, args...)
	}

	err := helm.versionOK()
	if err != nil {
		fmt.Printf("helm does not meet version constraints. Falling back to docker verion\n error: %s\n", err)
		return helm.runInDocker(env, workdir, args...)
	}

	fmt.Println("Using native helm")
	return helm.runNative(env, workdir, args...)
}

func (helm Helm) versionOK() error {
	devtoolData, err := getTool(ToolsDockerfile, "helm")
	if err != nil {
		return err
	}
	// example v3.17.1+g980d8ac
	out, err := sh.Output("helm", "version", "--short")
	if err != nil {
		return err
	}
	current, err := version.NewVersion(strings.Split(out, "+")[0])
	if err != nil {
		return err
	}
	devtool, err := version.NewVersion(devtoolData.version)
	if err != nil {
		return err
	}
	return versionInRange(devtool, current, 5)
}

func (helm Helm) runNative(env map[string]string, workdir string, args ...string) (string, string, error) {
	outs := setupStdOutErr(false)
	_, err := core.ExecAt(env, outs.StdOut, outs.StdErr, workdir, "helm", helm.addDefautsArgs(args...)...)

	return outs.printOut(), outs.printErr(), err
}

func (helm Helm) runInDocker(env map[string]string, workdir string, args ...string) (string, string, error) {
	devtool, err := getTool(ToolsDockerfile, "helm")
	if err != nil {
		return "", "", err
	}

	absWorkdir, err := filepath.Abs(workdir)
	if err != nil {
		return "", "", err
	}

	helmArgs := helm.addDefautsArgs(args...)
	outputMountArgs, helmArgs := helmOutputDirMount(absWorkdir, helmArgs)

	dockerArgs := []string{
		"--volume", fmt.Sprintf("%s:/app", absWorkdir), // Mount the source code
		"--workdir", "/app", // set workdir to where we want to run
	}
	dockerArgs = append(dockerArgs, outputMountArgs...)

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
	runArgs = append(runArgs, helmArgs...)

	outs := setupStdOutErr(false)
	_, err = sh.Exec(env, outs.StdOut, outs.StdErr, "docker", runArgs...)

	return outs.printOut(), outs.printErr(), err
}

// helmOutputDirMount checks helm args for --output-dir, mounts the resolved
// host directory into the container at /output when it exists, and rewrites
// the flag value to /output so rendered files persist on the host.
func helmOutputDirMount(workdir string, args []string) ([]string, []string) {
	rewritten := slices.Clone(args)
	flagIdx := -1
	var rawDir string
	equalsForm := false

	for i := 0; i < len(rewritten); i++ {
		arg := rewritten[i]
		if arg == "--" {
			break
		}
		if arg == "--output-dir" && i+1 < len(rewritten) {
			flagIdx = i + 1
			rawDir = rewritten[i+1]
			equalsForm = false
			i++
		} else if dir, ok := strings.CutPrefix(arg, "--output-dir="); ok {
			flagIdx = i
			rawDir = dir
			equalsForm = true
		}
	}

	if flagIdx == -1 || rawDir == "" {
		return nil, rewritten
	}

	hostDir := rawDir
	if !filepath.IsAbs(hostDir) {
		hostDir = filepath.Join(workdir, hostDir)
	}
	hostDir = filepath.Clean(hostDir)

	info, err := os.Stat(hostDir)
	if err != nil || !info.IsDir() {
		return nil, rewritten
	}

	if equalsForm {
		rewritten[flagIdx] = "--output-dir=" + helmDockerOutputDir
	} else {
		rewritten[flagIdx] = helmDockerOutputDir
	}

	return []string{"--volume", fmt.Sprintf("%s:%s", hostDir, helmDockerOutputDir)}, rewritten
}

func (helm Helm) addDefautsArgs(args ...string) []string {
	return args
}

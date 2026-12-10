package devtool

import (
	"bytes"
	_ "embed"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/coopnorge/mage/internal/core"
	"github.com/hashicorp/go-version"
	"github.com/magefile/mage/mg"
	"github.com/magefile/mage/sh"
)

// ToolsDockerfile the content of tools.Dockerfile
//
//go:embed tools.Dockerfile
var ToolsDockerfile string

// GetImageName returns the name of a devtools OCI image
func GetImageName(target string) (string, error) {
	repository := "unknown-coopnorge"
	// Try to fetch repo-info from debug-info
	if info, ok := debug.ReadBuildInfo(); ok {
		if info.Main.Path != "" {
			repository = info.Main.Path
		}
	}
	return fmt.Sprintf("ocreg.invalid/%s/%s-devtool:latest", repository, target), nil
}

// Run will run the specified command with arguments in the
// specified Docker image
func Run(tool string, dockerRunArgs []string, cmd string, args ...string) error {
	return RunWith(nil, tool, dockerRunArgs, cmd, args...)
}

// RunWith will run the specified command with arguments in the
// specified Docker image with environment variables defined.
func RunWith(env map[string]string, tool string, dockerRunArgs []string, cmd string, args ...string) error {
	image, err := GetImageName(tool)
	if err != nil {
		return err
	}

	call := []string{
		"run",
		"--rm",
		"--platform", fmt.Sprintf("linux/%s", runtime.GOARCH),
	}

	call = append(call, dockerRunArgs...)
	call = append(call, image, cmd)
	call = append(call, args...)
	return sh.RunWithV(env, "docker", call...)
}

// Build allow a mage target to depend on a Docker image. This will
// pull the image from a Docker registry.
func Build(tool, dockerfile string) error {
	// This is a bit hacky to use the local go binary instead of the container.
	// We don't need to build a dependency here
	// this is used for running the integration tests on targets.
	if os.Getenv("GO_RUNTIME") == "local" && tool == "golang" {
		return nil
	}

	file, cleanup, err := core.WriteTempFile(core.OutputDir, fmt.Sprintf("%s.Dockerfile", tool), dockerfile)
	if err != nil {
		return err
	}
	defer cleanup()

	imageName, err := GetImageName(tool)
	if err != nil {
		return err
	}

	path, cleanup, err := core.MkdirTemp()
	if err != nil {
		return nil
	}
	defer cleanup()

	selectedTool, err := archSelector(tool, dockerfile)
	if err != nil {
		return err
	}

	return sh.RunV(
		"docker", "buildx", "build",
		"--platform", fmt.Sprintf("linux/%s", runtime.GOARCH),
		"-f", file,
		"--target", selectedTool,
		"-t", imageName,
		"--load",
		path,
	)
}

// archSelector tries to select a devtool for a certain architecture.
// It will select the architecture based first, then fallbackback on universal
// and errors if not fitting tool is found.
func archSelector(tool, dockerfile string) (string, error) {
	targets := []string{}
	for _, line := range strings.Split(dockerfile, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 3 {
			targets = append(targets, fields[3])
		}
	}

	archTool := fmt.Sprintf("%s-%s", tool, runtime.GOARCH)
	switch {
	case slices.Contains(targets, archTool):
		return archTool, nil
	case slices.Contains(targets, tool):
		return tool, nil
	default:
		return "", fmt.Errorf("unable to find devtool for tool \"%s\" for the host architecture %s or universal", tool, runtime.GOARCH)
	}
}

// isCommandAvailable checks if the named application binary is in the system's PATH.
func isCommandAvailable(name string) bool {
	// LookPath searches for an executable file in the directories named by the PATH environment variable.
	// If it finds the file, it returns the path to the executable.
	// If it does not find the file, it returns an error.
	_, err := exec.LookPath(name)
	return err == nil
}

// versionInRange checks that current is at least devtool's minor minus
// minorOffset (floored at 0) and within the same major version as devtool.
func versionInRange(devtool, current *version.Version, minorOffset int) error {
	major := devtool.Segments()[0]
	minMinor := max(devtool.Segments()[1]-minorOffset, 0)
	constraintString := fmt.Sprintf(">= %d.%d, < %d", major, minMinor, major+1)
	constraint, err := version.NewConstraint(constraintString)
	if err != nil {
		return err
	}
	if !constraint.Check(current) {
		return fmt.Errorf("version found %s does not match constraint %s", current.Original(), constraint.String())
	}
	return nil
}

type dockerDevTool struct {
	registry string
	image    string
	version  string
	sha      string
	alias    string
}

func getTool(dockerfile string, tool string) (*dockerDevTool, error) {
	// FROM docker.io/library/golang:1.25.5@sha256:36b4f45d2874905b9e8573b783292629bcb346d0a70d8d7150b6df545234818f AS golang
	devtool := dockerDevTool{}
	for line := range strings.SplitSeq(dockerfile, "\n") {
		parts := strings.Fields(line)
		if strings.ToUpper(parts[0]) != "FROM" {
			continue
		}
		if parts[len(parts)-1] == tool {
			image := strings.Split(parts[1], ":")
			devtool.alias = tool
			devtool.image = parts[1]
			devtool.registry = image[0]
			devtool.version = strings.Split(image[1], "@")[0]
			devtool.sha = fmt.Sprintf("sha256:%s", image[len(image)-1])
			return &devtool, nil
		}
	}
	return &devtool, fmt.Errorf("unable to find devtool %s", tool)
}

// devtoolOutput represents the output of a devtool to stdout and stderr
type devtoolOutput struct {
	// StdOut is the stdout stream to the console
	StdOut io.Writer
	// StdErr is the stderr stream to the console
	StdErr io.Writer
	// BufOut is the stdout to a buffer
	BufOut *bytes.Buffer
	// Buferr is the stdout to a buffer
	BufErr *bytes.Buffer
}

// setupStdOutErr setups up multi iowriters and resturns one for
// stdout and one for stderr. The multi writer for std out will
// write to a buffer and if mage is run verbose will output to stdout. If non
// verbose, stdout will be redirected to io.Discard
// Stderr will always outoput to stderr and to a buffer.
func setupStdOutErr(alwaysStdOut bool) devtoolOutput {
	bufOut := &bytes.Buffer{}
	bufErr := &bytes.Buffer{}
	var stdOutDevice io.Writer
	if mg.Verbose() || alwaysStdOut {
		stdOutDevice = os.Stdout
	} else {
		stdOutDevice = io.Discard
	}

	stdout := io.MultiWriter(bufOut, stdOutDevice)
	stderr := io.MultiWriter(bufErr, os.Stderr)

	return devtoolOutput{
		StdOut: stdout,
		StdErr: stderr,
		BufOut: bufOut,
		BufErr: bufErr,
	}
}

// printOut returns the bufOut in strings  with new lines.
func (o devtoolOutput) printOut() string {
	return strings.TrimSuffix((o.BufOut).String(), "\n")
}

// printErr returns the bufErr in stringswith new lines.
func (o devtoolOutput) printErr() string {
	return strings.TrimSuffix((o.BufErr).String(), "\n")
}

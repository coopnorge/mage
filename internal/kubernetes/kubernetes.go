// Package kubernetes has the concern of validating pallets
package kubernetes

import (
	"bytes"
	"cmp"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template"
	"unicode/utf8"

	"github.com/coopnorge/mage/internal/core"
	"github.com/coopnorge/mage/internal/devtool"
	"github.com/coopnorge/mage/internal/git"
	"github.com/coopnorge/mage/internal/github"
	"github.com/coopnorge/mage/internal/k8sschemas"
)

// SkipKubeScoreEnv is the environment variable that skips kube-score checks
// when set to a truthy boolean value (for example "true" or "1").
const SkipKubeScoreEnv = "SKIP_KUBE_SCORE"

var (
	helm        devtool.Helm
	kubeconform devtool.KubeConform
	kubescore   devtool.KubeScore
	dyff        devtool.Dyff
)

// HelmChart represents a helmchart with the path env and valuefiles
type HelmChart struct {
	path       string
	env        string
	valueFiles []string
}

func isHelmChart(p string, d fs.DirEntry) bool {
	if !d.IsDir() {
		return false
	}
	return core.FileExists(filepath.Join(p, "Chart.yaml"))
}

// RenderTemplates renders the templates of a specific helm chart. It required
// a destination. If the dest is a folder it will render the files separate. If
// it is a file, then it will render all in 1 temiplate.
// When third argument is set to true it will try to render even if some
// files are not there. This is used when rendering a template which is in
// unknown state
func RenderTemplates(chart HelmChart, dest string, try bool) error {
	if try {
		// if the chart does not exist it will just return an empty dir, which
		// we can diff against
		if !core.FileExists(filepath.Join(chart.path, "Chart.yaml")) {
			return nil
		}
	}

	valueFilesFlags := []string{}
	for _, file := range chart.valueFiles {
		fp := filepath.Join(chart.path, file)
		if try {
			// when in try, continue if file does not exist
			if !core.FileExists(fp) {
				continue
			}
		}
		valueFilesFlags = append(valueFilesFlags, "--values")
		valueFilesFlags = append(valueFilesFlags, file)
	}
	caps, err := loadClusterCapabilities()
	if err != nil {
		return fmt.Errorf("loading cluster capabilities: %w", err)
	}

	args := []string{}
	args = append(args, "template")
	if caps != nil {
		args = append(args, helmCapabilityFlags(caps.ForEnv(chart.env))...)
	}
	args = append(args, valueFilesFlags...)
	if filepath.Ext(dest) == "" {
		args = append(args, "--output-dir")
		args = append(args, dest)
	}
	args = append(args, ".")

	// make path abs when it is not, required for running in docker
	path := chart.path
	if filepath.IsLocal(chart.path) {
		base, err := core.GetRepoRoot()
		if err != nil {
			return err
		}
		path = filepath.Join(base, chart.path)
	}
	// make sure dependencies are there
	depstatus, _, err := helm.Run(nil, path, "dep", "list", ".")
	if err != nil {
		return fmt.Errorf("failed to check dependencies. Please remove all contents %s/charts. Error: %w", chart.path, err)
	}
	if !depStatusOK(depstatus) {
		_, _, err := helm.Run(nil, path, "dep", "up", ".")
		if err != nil {
			return err
		}
	}
	out, _, err := helm.Run(nil, path, args...)
	if filepath.Ext(dest) != "" {
		fmt.Printf("write to file %s\n", dest)
		return os.WriteFile(dest, []byte(out), 0o644)
	}
	return err
}

func depStatusOK(input string) bool {
	lines := strings.Split(strings.TrimSpace(input), "\n")
	for i, line := range lines {
		if i == 0 {
			// skip header
			continue
		}

		fields := strings.Fields(line)
		if len(fields) != 3 {
			// cheap check if the command produces a sensible result
			return false
		}

		status := fields[len(fields)-1]
		if status != "ok" {
			return false
		}
	}

	return true
}

// DiffTemplates will create a diff of the rendered templates of a helmchart
// compared to the main branch
func DiffTemplates(chart HelmChart) error {
	// dyff between a/helloworld/charts/app/templates/ b/helloworld/charts/app/templates/ -o github

	diffDir, cleanupDiffDir, err := core.MkdirTemp()
	defer cleanupDiffDir()
	if err != nil {
		return err
	}
	branchFilename := fmt.Sprintf("branch-%s-%s.yaml", filepath.Base(chart.path), chart.env)
	mainFilename := fmt.Sprintf("main-%s-%s.yaml", filepath.Base(chart.path), chart.env)

	err = RenderTemplates(chart, filepath.Join(diffDir, branchFilename), false)
	if err != nil {
		return err
	}

	mainWorktree, worktreeCleanup, err := git.Worktree("main")
	if err != nil {
		return err
	}
	defer worktreeCleanup()
	// create a chart object for the chart in the main branch
	mainChart := HelmChart{
		path:       filepath.Join(mainWorktree, chart.path),
		env:        chart.env,
		valueFiles: chart.valueFiles,
	}

	err = RenderTemplates(mainChart, filepath.Join(diffDir, mainFilename), true)
	if err != nil {
		return err
	}

	args := []string{
		"--color", "on",
		"--truecolor", "on",
		"between",
		// ignore diff on label metadata.labels.helm.sh/chart
		"--exclude-regexp", `.*helm.sh/chart`,
	}
	if github.InCI() {
		args = append(args, "--output", "github")
	}

	args = append(args, mainFilename, branchFilename)

	fmt.Printf("---\nDiff compared to main of \nchart: %s\nenv: %s\n---\n", chart.path, chart.env)
	out, _, err := dyff.Run(nil, diffDir, args...)

	if github.InCI() {
		path := filepath.Join("var", "kubernetes", "diff", fmt.Sprintf("%s-%s.md", filepath.Base(chart.path), chart.env))
		err := os.MkdirAll(filepath.Dir(path), 0o755)
		if err != nil {
			return err
		}

		title := fmt.Sprintf("%s %s", filepath.Base(chart.path), chart.env)
		changes := strings.Count(out, "!")
		var summary string
		switch {
		case changes == 0:
			summary = "No changes"
		case changes == 1:
			summary = "1 change"
		case changes > 1:
			summary = fmt.Sprintf("%d changes", changes)
		default:
			summary = fmt.Sprintf("Could not count changes, found %d", changes)
		}
		md, err := diffMarkdownTemplate(title, summary, out, 64000)
		if err != nil {
			return err
		}
		err = os.WriteFile(path, []byte(md), 0o644)
		if err != nil {
			return err
		}

		searchString := fmt.Sprintf("### Kubernetes templates for %s", title)

		found, id, err := github.FindCommentInPR(searchString)
		if err != nil {
			return err
		}
		if found {
			err := github.HideComment(id)
			if err != nil {
				return err
			}
		}
		return github.CreateCommentInPR(path)
	}
	return err
}

func diffMarkdownTemplate(title, summary, diff string, limit int) (string, error) {
	// make sure template are not to long
	diffNote := ""
	if utf8.RuneCountInString(diff) > limit {
		diff = diff[:limit]
		diffNote = fmt.Sprintf("# !!NOTE diff has been cut of because it is longer than %d. Full diff is in action log.", limit)
	}

	// cleanup colorcoding
	const ansi = "[\u001b\u009b][[()#;?]*(?:[0-9]{1,4}(?:;[0-9]{0,4})*)?[0-9A-ORZcf-nqry=><]"
	re := regexp.MustCompile(ansi)
	diff = re.ReplaceAllString(diff, "")
	data := map[string]string{
		"Title":    title,
		"Summary":  summary,
		"Diff":     diff,
		"DiffNote": diffNote,
	}

	funcMap := template.FuncMap{
		"tripplebacktick": func() string { return "```" },
	}

	const mdTemplate = `### Kubernetes templates for {{.Title}}

<details><summary>{{ .Summary }}</summary>
{{.DiffNote}}
{{tripplebacktick}}diff
{{ .Diff }}
{{tripplebacktick}}
</details>
`
	tmpl, err := template.New("md").Funcs(funcMap).Parse(mdTemplate)
	if err != nil {
		return "", err
	}

	var buf bytes.Buffer
	err = tmpl.Execute(&buf, data)
	return buf.String(), err
}

// FindHelmCharts will search through the base directory to find the
// all helm charts
func FindHelmCharts(base string) ([]HelmChart, error) {
	directories := []string{}
	charts := []HelmChart{}

	err := filepath.WalkDir(base, func(workDir string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if core.IsDotDirectory(workDir, d) {
			return filepath.SkipDir
		}
		if !isHelmChart(workDir, d) {
			return nil
		}
		directories = append(directories, workDir)
		return filepath.SkipDir
	})
	if err != nil {
		return nil, err
	}
	for _, dir := range directories {
		envFiles, err := detectHelmEnvironments(dir)
		if err != nil {
			return nil, err
		}
		if len(envFiles) == 0 {
			if core.FileExists(filepath.Join(dir, "values.yaml")) {
				charts = append(charts, HelmChart{
					path:       dir,
					env:        "default",
					valueFiles: []string{"values.yaml"},
				})
			}
			continue
		}
		for _, ef := range envFiles {
			valueFiles := findHelmValues(dir, ef.file)
			// skip if we find no env specific values
			if len(valueFiles) == 0 {
				continue
			}
			charts = append(charts, HelmChart{
				path:       dir,
				env:        ef.env,
				valueFiles: valueFiles,
			})
		}
	}
	return charts, nil
}

// ListHelmCharts list the found helm charts in this repository
func ListHelmCharts(charts []HelmChart) {
	for _, chart := range charts {
		fmt.Printf("---\n")
		fmt.Printf("path: %s\n", chart.path)
		fmt.Printf("environment: %s\n", chart.env)
		fmt.Printf("valueFiles: [\"%s\"]\n", strings.Join(chart.valueFiles, "\", \""))
	}
}

// ValidateWithKubeConform will run kubeconform validation on a supplied
// HelmChart
func ValidateWithKubeConform(chart HelmChart) error {
	dest, cleanup, err := core.MkdirTemp()
	defer cleanup()
	if err != nil {
		return err
	}
	err = RenderTemplates(chart, dest, false)
	if err != nil {
		return err
	}
	schemaLoc, skipped, err := k8sschemas.ResolveLocation(k8sschemas.SubdirAPIPlatform)
	if err != nil {
		return err
	}
	files, err := core.ListFilesRecursively(dest, "*.yaml")
	if err != nil {
		return err
	}
	args := []string{
		"-schema-location", "default",
	}
	if skipped {
		skipGVKs, err := collectCustomResourceSkipGVKs(dest, files)
		if err != nil {
			return err
		}
		fmt.Printf("Skipping Coop Kubernetes schemas for %s %s because %s is enabled\n", filepath.Base(chart.path), chart.env, k8sschemas.SkipEnv)
		if len(skipGVKs) > 0 {
			args = append(args, "-skip", strings.Join(skipGVKs, ","))
		}
	} else {
		args = append(args, "--schema-location", schemaLoc)
	}
	args = append(args, files...)
	github.StartLogGroup("kubeconform")
	out, _, err := kubeconform.Run(nil, dest, args...)
	github.EndLogGroup()
	if github.InCI() && err != nil {
		github.PrintActionMessage("error", fmt.Sprintf("kubeconform failed for %s %s", filepath.Base(chart.path), chart.env), out)
	}
	return err
}

// SkipKubeScore reports whether kube-score validation should be skipped.
// It is opt-in via the environment variable [SkipKubeScoreEnv].
func SkipKubeScore() bool {
	skip, err := strconv.ParseBool(os.Getenv(SkipKubeScoreEnv))
	return err == nil && skip
}

// ValidateWithKubeScore will run kube-score validation on a supplied HelmChart
func ValidateWithKubeScore(chart HelmChart) error {
	if SkipKubeScore() {
		fmt.Printf("Skipping kube-score for %s %s because %s is enabled\n", filepath.Base(chart.path), chart.env, SkipKubeScoreEnv)
		return nil
	}
	dest, cleanup, err := core.MkdirTemp()
	defer cleanup()
	if err != nil {
		return err
	}
	err = RenderTemplates(chart, dest, false)
	if err != nil {
		return err
	}
	args := []string{
		"score",
		"--ignore-container-cpu-limit", // We cannot ignore cpu limit as a annotation. Only all resources can be ignored.
	}

	files, err := core.ListFilesRecursively(dest, "*.yaml")
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return nil
	}
	args = append(args, files...)
	github.StartLogGroup("kube-score")
	out, _, err := kubescore.Run(nil, dest, args...)
	github.EndLogGroup()
	if github.InCI() && err != nil {
		github.PrintActionMessage("error", fmt.Sprintf("kubecore failed for %s %s", filepath.Base(chart.path), chart.env), out)
	}
	return err
}

// HasChanges checks if the current branch has helmchart changes
// from the main branch
func HasChanges() (bool, error) {
	changedFiles, err := git.DiffToMain()
	if err != nil {
		return false, err
	}
	charts, err := FindHelmCharts(".")
	if err != nil {
		return false, err
	}
	paths := []string{}
	for _, chart := range charts {
		paths = append(paths, chart.path)
	}
	// always trigger on go.mod/sum and workflows because of changes in ci.
	additionalGlobs := []string{"go.mod", "go.sum", ".github/workflows/*"}
	return core.CompareChangesToPaths(changedFiles, paths, additionalGlobs)
}

type helmEnvFile struct {
	env  string
	file string
}

// findHelmValues returns the value files for a specific environment file in
// Helm rendering order: ["values.yaml", envFile] (or only [envFile] if no base
// values.yaml exists).
func findHelmValues(dir string, envFile string) []string {
	if !core.FileExists(filepath.Join(dir, envFile)) {
		return []string{}
	}
	files := []string{}
	if core.FileExists(filepath.Join(dir, "values.yaml")) {
		files = append(files, "values.yaml")
	}
	files = append(files, envFile)
	return files
}

// detectHelmEnvironments detects all distinct environments from values-*.yaml
// and *-values.yaml files in dir, using the full environment identifier so
// files like values-management-prod.yaml, values-api-prod.yaml,
// management-staging-values.yaml, and api-production-values.yaml stay
// separate.
func detectHelmEnvironments(dir string) ([]helmEnvFile, error) {
	patterns := []string{"values-*.yaml", "*-values.yaml"}
	seenFiles := map[string]struct{}{}
	seenEnvs := map[string]string{}
	environments := []helmEnvFile{}

	for _, pattern := range patterns {
		matches, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			return nil, err
		}
		for _, environmentFile := range matches {
			base := filepath.Base(environmentFile)
			if _, ok := seenFiles[base]; ok {
				continue
			}
			seenFiles[base] = struct{}{}

			var environment string
			switch {
			case strings.HasPrefix(base, "values-") && strings.HasSuffix(base, ".yaml"):
				environment = strings.TrimSuffix(strings.TrimPrefix(base, "values-"), ".yaml")
			case strings.HasSuffix(base, "-values.yaml"):
				environment = strings.TrimSuffix(base, "-values.yaml")
			}
			if environment == "" {
				continue
			}
			if prevFile, exists := seenEnvs[environment]; exists {
				return nil, fmt.Errorf("duplicate helm environment %q in %s: %s and %s", environment, dir, prevFile, base)
			}
			seenEnvs[environment] = base
			environments = append(environments, helmEnvFile{
				env:  environment,
				file: base,
			})
		}
	}

	slices.SortFunc(environments, func(a, b helmEnvFile) int {
		return cmp.Compare(a.env, b.env)
	})
	return environments, nil
}

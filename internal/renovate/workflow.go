package renovate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	defaultWorkflowRepo = "coopnorge/github-workflow-renovate"
	defaultWorkflowPath = ".github/workflows/renovate.yaml"
	defaultConfigFile   = ".github/renovate.json5"
	defaultRawBaseURL   = "https://raw.githubusercontent.com"
)

var (
	// matches expressions like: ${{ env.RENOVATE_ONBOARDING || 'false' }}
	envFallbackExprRe = regexp.MustCompile(`^\$\{\{\s*env\.[A-Za-z0-9_]+\s*\|\|\s*'((?:[^']|'')*)'\s*\}\}$`)
	// matches quoted strings containing github>coopnorge/github-workflow-renovate...
	basePresetQuotedRe = regexp.MustCompile(`["'](github>coopnorge/github-workflow-renovate(?::[^"'#\s]+)?(?:#[^"'\s]+)?)["']`)
)

// workflowConfig describes how a consumer repository invokes
// coopnorge/github-workflow-renovate in its GitHub Actions workflow.
type workflowConfig struct {
	WorkflowFile       string
	Repo               string
	Ref                string
	ConfigFile         string
	ExtraEnvVars       map[string]string
	PostUpgradeCommand string
}

// baseWorkflowConfig holds the Renovate image and global environment extracted
// from coopnorge/github-workflow-renovate/.github/workflows/renovate.yaml.
type baseWorkflowConfig struct {
	Image string
	Env   map[string]string
}

type presetRef struct {
	Raw    string
	Preset string // empty means default preset (default.json / default.json5)
	Ref    string // empty means inherit workflow ref
}

type consumerWorkflowYAML struct {
	Jobs map[string]struct {
		Uses string         `yaml:"uses"`
		With map[string]any `yaml:"with"`
	} `yaml:"jobs"`
}

type baseWorkflowYAML struct {
	Env  map[string]string `yaml:"env"`
	Jobs map[string]struct {
		Env   map[string]string `yaml:"env"`
		Steps []struct {
			Name string            `yaml:"name"`
			Env  map[string]string `yaml:"env"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

// discoverConsumerWorkflow searches .github/workflows for a workflow calling
// coopnorge/github-workflow-renovate/.github/workflows/renovate.yaml@<ref>.
// Returns (nil, nil) if no such workflow exists.
func discoverConsumerWorkflow(root string) (*workflowConfig, error) {
	candidates := candidateWorkflowFiles(root)
	for _, relPath := range candidates {
		fullPath := filepath.Join(root, relPath)
		data, err := os.ReadFile(fullPath)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, fmt.Errorf("failed to read workflow %s: %w", relPath, err)
		}

		wf, err := parseConsumerWorkflow(relPath, data)
		if err != nil {
			return nil, fmt.Errorf("failed to parse workflow %s: %w", relPath, err)
		}
		if wf != nil {
			return wf, nil
		}
	}
	return nil, nil
}

func candidateWorkflowFiles(root string) []string {
	preferred := []string{
		".github/workflows/renovate.yaml",
		".github/workflows/renovate.yml",
	}
	seen := make(map[string]bool, len(preferred))
	result := make([]string, 0, len(preferred))
	for _, p := range preferred {
		if _, err := os.Stat(filepath.Join(root, p)); err == nil {
			result = append(result, p)
			seen[p] = true
		}
	}

	entries, err := os.ReadDir(filepath.Join(root, ".github", "workflows"))
	if err != nil {
		return result
	}
	var extras []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext != ".yaml" && ext != ".yml" {
			continue
		}
		rel := filepath.ToSlash(filepath.Join(".github", "workflows", e.Name()))
		if seen[rel] {
			continue
		}
		extras = append(extras, rel)
	}
	sort.Strings(extras)
	return append(result, extras...)
}

func parseConsumerWorkflow(relPath string, data []byte) (*workflowConfig, error) {
	var parsed consumerWorkflowYAML
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		return nil, err
	}

	const usesPrefix = defaultWorkflowRepo + "/" + defaultWorkflowPath + "@"

	jobNames := make([]string, 0, len(parsed.Jobs))
	for name := range parsed.Jobs {
		jobNames = append(jobNames, name)
	}
	sort.Strings(jobNames)

	for _, name := range jobNames {
		job := parsed.Jobs[name]
		if !strings.HasPrefix(job.Uses, usesPrefix) {
			continue
		}
		ref := strings.TrimSpace(strings.TrimPrefix(job.Uses, usesPrefix))
		if ref == "" {
			return nil, fmt.Errorf("job %q references %s without a ref", name, defaultWorkflowRepo)
		}

		cfg := &workflowConfig{
			WorkflowFile: relPath,
			Repo:         defaultWorkflowRepo,
			Ref:          ref,
			ConfigFile:   defaultConfigFile,
			ExtraEnvVars: map[string]string{},
		}

		if rawConfigFile, ok := job.With["config-file"]; ok {
			if s, ok := rawConfigFile.(string); ok && strings.TrimSpace(s) != "" {
				cfg.ConfigFile = filepath.ToSlash(filepath.Clean(strings.TrimSpace(s)))
			}
		}

		if rawExtraEnv, ok := job.With["extra-env-vars"]; ok {
			if s, ok := rawExtraEnv.(string); ok {
				for key, val := range parseExtraEnvVars(s) {
					if strings.HasPrefix(key, "RENOVATE_") {
						cfg.ExtraEnvVars[key] = val
					}
				}
			}
		}

		if rawPostUpgrade, ok := job.With["post-upgrade-command"]; ok {
			if s, ok := rawPostUpgrade.(string); ok && strings.TrimSpace(s) != "" {
				cfg.PostUpgradeCommand = s
			}
		}

		return cfg, nil
	}

	return nil, nil
}

func parseExtraEnvVars(raw string) map[string]string {
	result := map[string]string{}
	for line := range strings.SplitSeq(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		result[key] = val
	}
	return result
}

func buildPostUpgradeTasksEnv(postUpgradeCommand string) (string, error) {
	commands := []string{}
	for line := range strings.SplitSeq(postUpgradeCommand, "\n") {
		if line == "" {
			continue
		}
		commands = append(commands, line)
	}
	if len(commands) == 0 {
		return "", nil
	}
	payload := struct {
		Commands      []string `json:"commands"`
		ExecutionMode string   `json:"executionMode"`
	}{
		Commands:      commands,
		ExecutionMode: "branch",
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func parseBaseWorkflow(data []byte) (*baseWorkflowConfig, error) {
	var parsed baseWorkflowYAML
	if err := yaml.Unmarshal(data, &parsed); err != nil {
		return nil, fmt.Errorf("failed to parse base renovate workflow YAML: %w", err)
	}

	imageName := strings.TrimSpace(parsed.Env["RENOVATE_IMAGE"])
	version := strings.TrimSpace(parsed.Env["RENOVATE_VERSION"])
	if imageName == "" || version == "" {
		return nil, fmt.Errorf("base renovate workflow is missing RENOVATE_IMAGE (%q) or RENOVATE_VERSION (%q)", imageName, version)
	}

	env := map[string]string{}

	// Collect static/default RENOVATE_* env vars from the Forward env step.
	skipKeys := map[string]bool{
		"RENOVATE_IMAGE":                true,
		"RENOVATE_VERSION":              true,
		"RENOVATE_CUSTOM_IMAGE":         true,
		"RENOVATE_CUSTOM_IMAGE_VERSION": true,
		"RENOVATE_APP_CLIENT_ID":        true,
		"RENOVATE_REPOSITORIES":         true,
		"RENOVATE_REPOSITORY_CACHE":     true,
		"RENOVATE_TOKEN":                true,
		"RENOVATE_GITHUB_COM_TOKEN":     true,
	}

	for _, job := range parsed.Jobs {
		for _, step := range job.Steps {
			if step.Name != "Forward env" {
				continue
			}
			for k, rawVal := range step.Env {
				if !strings.HasPrefix(k, "RENOVATE_") || skipKeys[k] {
					continue
				}
				if val, ok := resolveStaticEnvValue(rawVal); ok {
					env[k] = val
				}
			}
		}
	}

	return &baseWorkflowConfig{
		Image: fmt.Sprintf("%s:%s", imageName, version),
		Env:   env,
	}, nil
}

// resolveStaticEnvValue resolves plain literal values and simple
// "${{ env.X || 'default' }}" fallbacks from GitHub Actions workflow env blocks.
// Dynamic expressions referencing secrets, steps, github, or inputs return false.
func resolveStaticEnvValue(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	if !strings.Contains(trimmed, "${{") {
		return trimmed, true
	}
	matches := envFallbackExprRe.FindStringSubmatch(trimmed)
	if len(matches) == 2 {
		return strings.ReplaceAll(matches[1], "''", "'"), true
	}
	return "", false
}

func fetchRawFile(ctx context.Context, client *http.Client, rawBaseURL, token, repo, ref, filePath string) ([]byte, int, error) {
	reqURL := fmt.Sprintf("%s/%s/%s/%s", strings.TrimRight(rawBaseURL, "/"), repo, ref, strings.TrimLeft(filePath, "/"))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, 0, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("failed to fetch %s: %w", reqURL, err)
	}

	body, readErr := io.ReadAll(resp.Body)
	closeErr := resp.Body.Close()
	if readErr != nil {
		return nil, resp.StatusCode, errors.Join(readErr, closeErr)
	}
	if closeErr != nil {
		return nil, resp.StatusCode, closeErr
	}
	if resp.StatusCode != http.StatusOK {
		return nil, resp.StatusCode, fmt.Errorf("unexpected HTTP status %d fetching %s", resp.StatusCode, reqURL)
	}
	return body, resp.StatusCode, nil
}

// stripJSON5Comments removes // line comments and /* */ block comments while
// preserving string literals (both single- and double-quoted).
func stripJSON5Comments(input string) string {
	var b strings.Builder
	b.Grow(len(input))

	const (
		stateNormal = iota
		stateSingleQuote
		stateDoubleQuote
		stateLineComment
		stateBlockComment
	)

	state := stateNormal
	for i := 0; i < len(input); i++ {
		c := input[i]
		switch state {
		case stateNormal:
			if c == '/' && i+1 < len(input) && input[i+1] == '/' {
				state = stateLineComment
				i++
				continue
			}
			if c == '/' && i+1 < len(input) && input[i+1] == '*' {
				state = stateBlockComment
				i++
				continue
			}
			switch c {
			case '"':
				state = stateDoubleQuote
			case '\'':
				state = stateSingleQuote
			}
			b.WriteByte(c)
		case stateDoubleQuote:
			b.WriteByte(c)
			if c == '\\' && i+1 < len(input) {
				i++
				b.WriteByte(input[i])
			} else if c == '"' {
				state = stateNormal
			}
		case stateSingleQuote:
			b.WriteByte(c)
			if c == '\\' && i+1 < len(input) {
				i++
				b.WriteByte(input[i])
			} else if c == '\'' {
				state = stateNormal
			}
		case stateLineComment:
			if c == '\n' {
				b.WriteByte(c)
				state = stateNormal
			}
		case stateBlockComment:
			if c == '*' && i+1 < len(input) && input[i+1] == '/' {
				state = stateNormal
				i++
			}
		}
	}
	return b.String()
}

// extractBasePresetRefs extracts all github>coopnorge/github-workflow-renovate
// preset references from a JSON/JSON5 Renovate config file.
func extractBasePresetRefs(content string) []presetRef {
	cleaned := stripJSON5Comments(content)
	matches := basePresetQuotedRe.FindAllStringSubmatch(cleaned, -1)
	seen := make(map[string]bool, len(matches))
	refs := make([]presetRef, 0, len(matches))
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		raw := m[1]
		if seen[raw] {
			continue
		}
		seen[raw] = true
		refs = append(refs, parseBasePresetRef(raw))
	}
	return refs
}

func parseBasePresetRef(raw string) presetRef {
	rest := strings.TrimPrefix(raw, "github>"+defaultWorkflowRepo)
	ref := ""
	if before, after, ok := strings.Cut(rest, "#"); ok {
		rest = before
		ref = after
	}
	preset := ""
	if strings.HasPrefix(rest, ":") {
		preset = strings.TrimPrefix(rest, ":")
	}
	return presetRef{
		Raw:    raw,
		Preset: preset,
		Ref:    ref,
	}
}

func candidatePresetFilenames(preset string) []string {
	if preset == "" {
		return []string{"default.json", "default.json5"}
	}
	if strings.HasSuffix(preset, ".json") || strings.HasSuffix(preset, ".json5") {
		return []string{preset}
	}
	return []string{preset + ".json", preset + ".json5"}
}

func sanitizeRefPathSegment(ref string) string {
	r := strings.NewReplacer("/", "_", "\\", "_", "..", "_")
	return r.Replace(ref)
}

// fetchBasePresets recursively fetches all referenced coopnorge/github-workflow-renovate
// preset files and returns a map of relative path (<sanitized-ref>/<filename>) -> content.
func fetchBasePresets(
	ctx context.Context,
	client *http.Client,
	rawBaseURL, token, repo, defaultRef string,
	initialRefs []presetRef,
) (map[string][]byte, error) {
	files := map[string][]byte{}
	visited := map[string]bool{}
	queue := append([]presetRef(nil), initialRefs...)

	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]

		effectiveRef := current.Ref
		if effectiveRef == "" {
			effectiveRef = defaultRef
		}

		candidates := candidatePresetFilenames(current.Preset)
		var fetchedName string
		var content []byte
		var lastErr error
		alreadyVisited := false

		for _, name := range candidates {
			key := sanitizeRefPathSegment(effectiveRef) + "/" + name
			if visited[key] {
				alreadyVisited = true
				break
			}
			body, status, err := fetchRawFile(ctx, client, rawBaseURL, token, repo, effectiveRef, name)
			if err == nil {
				fetchedName = name
				content = body
				visited[key] = true
				files[key] = body
				break
			}
			lastErr = err
			if status != http.StatusNotFound {
				return nil, fmt.Errorf("failed to fetch base renovate preset %q at ref %q: %w", current.Raw, effectiveRef, err)
			}
		}

		if alreadyVisited {
			continue
		}
		if fetchedName == "" {
			return nil, fmt.Errorf("base renovate preset %q not found in %s at ref %q: %w", current.Raw, repo, effectiveRef, lastErr)
		}

		nested := extractBasePresetRefs(string(content))
		for _, child := range nested {
			if child.Ref == "" {
				child.Ref = effectiveRef
			}
			queue = append(queue, child)
		}
	}

	return files, nil
}

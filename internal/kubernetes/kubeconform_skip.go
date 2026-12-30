package kubernetes

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// builtinKubernetesAPIGroups lists the dotted *.k8s.io API groups shipped with
// Kubernetes itself whose schemas are covered by kubeconform's default schema
// set (plus apiextensions.k8s.io, where only CustomResourceDefinition is
// provided by coopnorge/k8s-schemas). Core resources (no group) and
// single-label groups without a dot (apps, autoscaling, batch, extensions,
// policy, or typos like appz) are also treated as built-in so unknown kinds or
// typos in built-in groups still fail kubeconform validation when Coop schemas
// are skipped.
var builtinKubernetesAPIGroups = map[string]struct{}{
	"admissionregistration.k8s.io": {},
	"apiextensions.k8s.io":         {},
	"apiregistration.k8s.io":       {},
	"authentication.k8s.io":        {},
	"authorization.k8s.io":         {},
	"certificates.k8s.io":          {},
	"coordination.k8s.io":          {},
	"discovery.k8s.io":             {},
	"events.k8s.io":                {},
	"flowcontrol.apiserver.k8s.io": {},
	"internal.apiserver.k8s.io":    {},
	"networking.k8s.io":            {},
	"node.k8s.io":                  {},
	"rbac.authorization.k8s.io":    {},
	"resource.k8s.io":              {},
	"scheduling.k8s.io":            {},
	"storage.k8s.io":               {},
	"storagemigration.k8s.io":      {},
}

// collectCustomResourceSkipGVKs scans rendered Kubernetes YAML files under root
// and returns a sorted, deduplicated list of kubeconform -skip GVK selectors
// ("<apiVersion>/<kind>") for custom resources whose schemas are normally
// supplied by coopnorge/k8s-schemas. Built-in Kubernetes API groups are never
// skipped so typos or invalid built-in manifests still fail validation.
func collectCustomResourceSkipGVKs(root string, relFiles []string) ([]string, error) {
	gvks := map[string]struct{}{}
	for _, rel := range relFiles {
		fullPath := filepath.Join(root, rel)
		if err := collectFileCustomResourceGVKs(fullPath, gvks); err != nil {
			return nil, err
		}
	}
	return slices.Sorted(maps.Keys(gvks)), nil
}

func collectFileCustomResourceGVKs(path string, gvks map[string]struct{}) (err error) {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("opening rendered manifest %s: %w", path, err)
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("closing rendered manifest %s: %w", path, closeErr))
		}
	}()

	dec := yaml.NewDecoder(f)
	for {
		var doc yaml.Node
		decodeErr := dec.Decode(&doc)
		if errors.Is(decodeErr, io.EOF) {
			return nil
		}
		if decodeErr != nil {
			// Let kubeconform report malformed YAML syntax directly rather than
			// swallowing or altering its validation error.
			return nil
		}
		collectNodeCustomResourceGVKs(&doc, gvks)
	}
}

func collectNodeCustomResourceGVKs(node *yaml.Node, gvks map[string]struct{}) {
	if node == nil || node.Kind == 0 {
		return
	}
	if node.Kind == yaml.DocumentNode {
		for _, child := range node.Content {
			collectNodeCustomResourceGVKs(child, gvks)
		}
		return
	}
	if node.Kind != yaml.MappingNode {
		return
	}

	var apiVersion, kind string
	var itemsNode *yaml.Node
	for i := 0; i+1 < len(node.Content); i += 2 {
		k := node.Content[i]
		v := node.Content[i+1]
		if k.Kind != yaml.ScalarNode {
			continue
		}
		switch k.Value {
		case "apiVersion":
			if v.Kind == yaml.ScalarNode {
				apiVersion = strings.TrimSpace(v.Value)
			}
		case "kind":
			if v.Kind == yaml.ScalarNode {
				kind = strings.TrimSpace(v.Value)
			}
		case "items":
			if v.Kind == yaml.SequenceNode {
				itemsNode = v
			}
		}
	}

	// kubeconform unpacks core v1/List objects and validates each item individually.
	if apiVersion == "v1" && kind == "List" && itemsNode != nil {
		for _, item := range itemsNode.Content {
			collectNodeCustomResourceGVKs(item, gvks)
		}
		return
	}

	if isSkippableCustomResourceGVK(apiVersion, kind) {
		gvks[apiVersion+"/"+kind] = struct{}{}
	}
}

func isSkippableCustomResourceGVK(apiVersion, kind string) bool {
	if apiVersion == "" || kind == "" {
		return false
	}
	// kubeconform -skip takes a comma-separated list of GVKs.
	if strings.ContainsAny(apiVersion, ", \t\r\n") || strings.ContainsAny(kind, ", \t\r\n/") {
		return false
	}
	group, version, ok := strings.Cut(apiVersion, "/")
	if !ok || group == "" || version == "" || strings.Contains(version, "/") {
		return false
	}
	// CustomResourceDefinition is absent from kubeconform's default schema set
	// and is shipped in coopnorge/k8s-schemas/api-platform/.
	if group == "apiextensions.k8s.io" && kind == "CustomResourceDefinition" {
		return true
	}
	if !strings.Contains(group, ".") {
		return false
	}
	_, isBuiltin := builtinKubernetesAPIGroups[group]
	return !isBuiltin
}

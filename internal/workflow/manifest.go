package workflow

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"github.com/pku-asal/cyberfield/internal/core"
	"gopkg.in/yaml.v3"
)

func ParseInitializationManifest(raw []byte, nodes []string) (core.InitializationManifest, error) {
	var manifest core.InitializationManifest
	if err := validateYAMLDocument(raw); err != nil {
		return manifest, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&manifest); err != nil {
		return manifest, fmt.Errorf("decode initialization manifest: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return manifest, fmt.Errorf("initialization manifest must contain one document")
	}
	if err := manifest.Validate(nodes); err != nil {
		return manifest, err
	}
	return manifest, nil
}
func ValidateInitializationPlaybook(raw []byte) error {
	if err := validateYAMLDocument(raw); err != nil {
		return err
	}
	var document any
	if err := yaml.Unmarshal(raw, &document); err != nil {
		return err
	}
	return inspectPlaybook(document)
}

func validateYAMLDocument(raw []byte) error {
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	var root yaml.Node
	if err := decoder.Decode(&root); err != nil {
		return err
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return fmt.Errorf("YAML must contain one document")
	}
	count := 0
	var walk func(*yaml.Node, int) error
	walk = func(n *yaml.Node, depth int) error {
		count++
		if count > 10000 || depth > 64 {
			return fmt.Errorf("YAML complexity limit exceeded")
		}
		if n.Kind == yaml.AliasNode || n.Tag == "!!merge" || n.Value == "<<" {
			return fmt.Errorf("YAML aliases and merges are forbidden")
		}
		if n.Kind == yaml.MappingNode {
			seen := map[string]bool{}
			for i := 0; i < len(n.Content); i += 2 {
				key := n.Content[i].Value
				if seen[key] {
					return fmt.Errorf("duplicate YAML key %q", key)
				}
				seen[key] = true
			}
		}
		for _, child := range n.Content {
			if err := walk(child, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(&root, 0)
}
func inspectPlaybook(value any) error {
	switch node := value.(type) {
	case []any:
		for _, item := range node {
			if err := inspectPlaybook(item); err != nil {
				return err
			}
		}
	case map[string]any:
		for key := range node {
			lower := strings.ToLower(key)
			if strings.Contains(lower, "connection_plugin") || lower == "ansible_connection_plugins" {
				return fmt.Errorf("scenario connection plugin configuration is forbidden")
			}
			if strings.Contains(lower, "include") || strings.Contains(lower, "import_tasks") || strings.Contains(lower, "import_role") {
				return fmt.Errorf("dynamic task inclusion is forbidden")
			}
		}
		if isPlaybookTask(node) && containsSecretReference(node) {
			noLog, ok := node["no_log"].(bool)
			if !ok || !noLog {
				return fmt.Errorf("task referencing cyberfield_values requires no_log: true")
			}
		}
		for _, child := range node {
			if err := inspectPlaybook(child); err != nil {
				return err
			}
		}
	}
	return nil
}
func isPlaybookTask(node map[string]any) bool {
	_, isPlay := node["hosts"]
	if isPlay {
		return false
	}
	for key := range node {
		if key == "tasks" || key == "handlers" || key == "pre_tasks" || key == "post_tasks" {
			return false
		}
		if strings.Contains(key, ".") || key == "copy" || key == "template" || key == "shell" || key == "command" {
			return true
		}
	}
	return false
}
func containsSecretReference(value any) bool {
	switch node := value.(type) {
	case string:
		return strings.Contains(node, "cyberfield_values")
	case []any:
		for _, v := range node {
			if containsSecretReference(v) {
				return true
			}
		}
	case map[string]any:
		for key, v := range node {
			if key == "no_log" {
				continue
			}
			if containsSecretReference(v) {
				return true
			}
		}
	}
	return false
}

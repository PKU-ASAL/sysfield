package workflow

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/pku-asal/cyberfield/internal/core"
	"gopkg.in/yaml.v3"
)

func ParseInitializationManifest(raw []byte, nodes []string) (core.InitializationManifest, error) {
	var manifest core.InitializationManifest
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&manifest); err != nil {
		return manifest, fmt.Errorf("decode initialization manifest: %w", err)
	}
	if err := manifest.Validate(nodes); err != nil {
		return manifest, err
	}
	return manifest, nil
}
func ValidateInitializationPlaybook(raw []byte) error {
	var document any
	if err := yaml.Unmarshal(raw, &document); err != nil {
		return err
	}
	return inspectPlaybook(document)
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

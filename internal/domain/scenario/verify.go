package scenario

import (
	"fmt"
	"os"
	"path/filepath"
)

// VerifyScenarioDirectory validates a scenario directory against the import
// spec's structural rules without requiring a running backend. It returns a
// list of human-readable problems; an empty list means the directory is valid.
//
// Semantic checks that need backend context (network pool, observation /
// initialization / verification validators) are intentionally left to the
// publish path (validateRawScenarioBundle).
func VerifyScenarioDirectory(directory string) []string {
	var problems []string
	add := func(format string, args ...any) { problems = append(problems, fmt.Sprintf(format, args...)) }

	manifestRaw, err := os.ReadFile(filepath.Join(directory, "scenario.yaml"))
	if err != nil {
		return []string{fmt.Sprintf("scenario.yaml: %v", err)}
	}
	manifest, err := parseScenarioBundleManifest(manifestRaw)
	if err != nil {
		return []string{fmt.Sprintf("scenario.yaml: %v", err)}
	}
	if manifest.Name == "" {
		add("scenario.yaml: name 必填")
	}
	if manifest.Provider == "" {
		add("scenario.yaml: provider 必填")
	}
	if manifest.Source == "" {
		add("scenario.yaml: source 必填")
	}
	if manifest.Verification == "" {
		add("scenario.yaml: verification 必填")
	}
	for _, ref := range []struct{ field, value string }{
		{"source", manifest.Source},
		{"verification", manifest.Verification},
		{"metadata", manifest.Metadata},
		{"observation", manifest.Observation},
		{"initialization", manifest.Initialization},
	} {
		if ref.value == "" {
			continue
		}
		if !SafeBundleReference(ref.value) {
			add("scenario.yaml: %s 引用不合法（不能是绝对路径或越出目录）: %q", ref.field, ref.value)
			continue
		}
		if _, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(ref.value))); err != nil {
			add("scenario.yaml: %s 引用的文件不可读: %s", ref.field, ref.value)
		}
	}

	if manifest.Source == "" || !SafeBundleReference(manifest.Source) {
		return problems
	}

	topologyRaw, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(manifest.Source)))
	if err != nil {
		add("拓扑 %s: %v", manifest.Source, err)
		return problems
	}
	nodes, err := ParseTopologyLogicalNodes(topologyRaw)
	if err != nil {
		add("拓扑 %s: %v", manifest.Source, err)
	} else if manifest.Metadata != "" && SafeBundleReference(manifest.Metadata) {
		metadataRaw, err := os.ReadFile(filepath.Join(directory, filepath.FromSlash(manifest.Metadata)))
		if err != nil {
			add("元数据 %s: %v", manifest.Metadata, err)
		} else if _, err := ValidateTopologyMetadata(metadataRaw, nodes); err != nil {
			add("元数据 %s: %v", manifest.Metadata, err)
		}
	}

	if _, _, err := BuildBundle(directory); err != nil {
		add("打包: %v", err)
	}
	return problems
}

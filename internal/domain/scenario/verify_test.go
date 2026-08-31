package scenario

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func writeVerifyFile(t *testing.T, dir, name, content string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644))
}

func validVerifyScenario(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeVerifyFile(t, root, "scenario.yaml", "name: test-scenario\nprovider: sysbox\nsource: topology.hcl\nverification: verification/services.yaml\n")
	writeVerifyFile(t, root, "topology.hcl", "resource \"sysbox_node\" \"gateway\" {}\n")
	writeVerifyFile(t, root, "verification/services.yaml", "services: []\n")
	return root
}

func TestVerifyScenarioDirectoryAcceptsValidScenario(t *testing.T) {
	require.Empty(t, VerifyScenarioDirectory(validVerifyScenario(t)))
}

func TestVerifyScenarioDirectoryReportsMissingManifest(t *testing.T) {
	root := t.TempDir()
	problems := VerifyScenarioDirectory(root)
	require.NotEmpty(t, problems)
	require.Contains(t, problems[0], "scenario.yaml")
}

func TestVerifyScenarioDirectoryReportsRequiredFields(t *testing.T) {
	root := t.TempDir()
	writeVerifyFile(t, root, "scenario.yaml", "name: test\nsource: topology.hcl\nverification: v.yaml\n")
	writeVerifyFile(t, root, "topology.hcl", "resource \"sysbox_node\" \"gateway\" {}\n")
	problems := VerifyScenarioDirectory(root)
	require.NotEmpty(t, problems)
	require.Contains(t, problems, "scenario.yaml: provider 必填")
}

func TestVerifyScenarioDirectoryRejectsUnsafeReference(t *testing.T) {
	root := t.TempDir()
	writeVerifyFile(t, root, "scenario.yaml", "name: test\nprovider: sysbox\nsource: ../topology.hcl\nverification: verification/services.yaml\n")
	writeVerifyFile(t, root, "topology.hcl", "resource \"sysbox_node\" \"gateway\" {}\n")
	writeVerifyFile(t, root, "verification/services.yaml", "services: []\n")
	problems := VerifyScenarioDirectory(root)
	require.NotEmpty(t, problems)
	require.Contains(t, strings.Join(problems, "\n"), "引用不合法")
}

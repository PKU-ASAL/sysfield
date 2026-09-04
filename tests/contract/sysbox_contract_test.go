package contract_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// requiredOperations mirrors docs/architecture.md section 7. Removing a row here
// without removing the corresponding consumer is how a contract silently shrinks.
var requiredOperations = []struct{ path, method string }{
	{"/v1/topologies", "get"},
	{"/v1/topologies/{topology}", "get"},
	{"/v1/topologies/{topology}/apply", "post"},
	{"/v1/topologies/{topology}/destroy", "post"},
	{"/v1/topologies/{topology}/reset", "post"},
}

func TestSysboxContractDeclaresEveryConsumedOperation(t *testing.T) {
	document := loadContract(t)
	paths, ok := document["paths"].(map[string]any)
	require.True(t, ok, "contract must declare paths")

	for _, operation := range requiredOperations {
		item, found := paths[operation.path].(map[string]any)
		require.Truef(t, found, "contract is missing path %s", operation.path)
		_, found = item[operation.method]
		require.Truef(t, found, "contract is missing %s %s", operation.method, operation.path)
	}
}

func TestSysboxContractDeclaresThreeValuedConditionStatus(t *testing.T) {
	document := loadContract(t)
	schema := contractSchema(t, document, "ConditionStatus")
	values, ok := schema["enum"].([]any)
	require.True(t, ok, "ConditionStatus must be an enum")

	present := map[string]bool{}
	for _, value := range values {
		text, isText := value.(string)
		require.True(t, isText, "enum values must be strings")
		present[text] = true
	}
	// Unknown must be distinguishable from False: "not evaluated yet" and
	// "evaluated and failed" drive different reconciler actions.
	require.Equal(t, map[string]bool{"True": true, "False": true, "Unknown": true}, present)
}

func TestSysboxContractDeclaresTopologyStatusFields(t *testing.T) {
	document := loadContract(t)
	schema := contractSchema(t, document, "TopologyStatus")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "TopologyStatus must declare properties")

	for _, field := range []string{"phase", "deadline_at", "conditions", "observed_revision"} {
		_, found := properties[field]
		require.Truef(t, found, "TopologyStatus is missing field %s", field)
	}
}

func TestSysboxContractDeclaresSensitiveApplyInputs(t *testing.T) {
	document := loadContract(t)
	schema := contractSchema(t, document, "ApplyRequest")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "ApplyRequest must declare properties")
	_, found := properties["inputs"]
	require.True(t, found, "ApplyRequest must carry sensitive inputs; canary injection depends on it")
}

func contractSchema(t *testing.T, document map[string]any, name string) map[string]any {
	t.Helper()
	components, ok := document["components"].(map[string]any)
	require.True(t, ok, "contract must declare components")
	schemas, ok := components["schemas"].(map[string]any)
	require.True(t, ok, "contract must declare component schemas")
	schema, ok := schemas[name].(map[string]any)
	require.Truef(t, ok, "contract is missing schema %s", name)
	return schema
}

func loadContract(t *testing.T) map[string]any {
	t.Helper()
	_, current, _, ok := runtime.Caller(0)
	require.True(t, ok)
	root := filepath.Clean(filepath.Join(filepath.Dir(current), "..", ".."))

	raw, err := os.ReadFile(filepath.Join(root, "api", "sysbox.v1.yaml"))
	require.NoError(t, err, "api/sysbox.v1.yaml must exist")

	document := map[string]any{}
	require.NoError(t, yaml.Unmarshal(raw, &document))
	return document
}

// This file checks that api/sysbox.v1.yaml — the TARGET contract CyberField
// requires from sysbox — declares everything the design depends on. It does not
// exercise any client.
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
	{"/v1/revisions", "post"},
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

// TestSysboxContractPublishesADirectoryTreeRevision pins the revision shape
// that replaces the old multi-step publish path: a revision is an entire
// project directory tree (path → base64 content), not a single HCL blob. A
// contract that dropped the files map would silently make modules/ and files/
// unaddressable.
func TestSysboxContractPublishesADirectoryTreeRevision(t *testing.T) {
	document := loadContract(t)
	request := contractSchema(t, document, "PublishRevisionRequest")
	requestProps, ok := request["properties"].(map[string]any)
	require.True(t, ok, "PublishRevisionRequest must declare properties")

	files, ok := requestProps["files"].(map[string]any)
	require.True(t, ok, "PublishRevisionRequest must carry a files map (the directory tree)")
	require.Equal(t, "object", files["type"], "files must be a path→content object")

	response := contractSchema(t, document, "PublishRevisionResponse")
	responseProps, ok := response["properties"].(map[string]any)
	require.True(t, ok, "PublishRevisionResponse must declare properties")
	_, found := responseProps["revision"]
	require.True(t, found, "PublishRevisionResponse must return the revision digest")
}

func TestSysboxContractDeclaresThreeValuedConditionStatus(t *testing.T) {
	// Unknown must be distinguishable from False: "not evaluated yet" and
	// "evaluated and failed" drive different reconciler actions. A fourth value
	// appearing without deliberate sign-off is itself a coordination failure
	// between the two repositories, so this set is asserted exactly.
	require.ElementsMatch(t,
		[]string{"True", "False", "Unknown"},
		contractEnum(t, loadContract(t), "ConditionStatus"))
}

func TestSysboxContractDeclaresTheConditionTypesReadyIsComposedOf(t *testing.T) {
	// Ready = Applied ∧ Provisioned ∧ Asserted. These four names are what the
	// reconciler switches on; a silent rename would pass every other test here
	// and break convergence downstream.
	require.ElementsMatch(t,
		[]string{"Applied", "Provisioned", "Asserted", "Ready"},
		contractEnum(t, loadContract(t), "ConditionType"))
}

func TestSysboxContractDeclaresEveryPhaseTheReconcilerSwitchesOn(t *testing.T) {
	require.ElementsMatch(t,
		[]string{"converging", "ready", "failed", "destroying", "gone"},
		contractEnum(t, loadContract(t), "Phase"))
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

func TestSysboxContractDeclaresTheDiagnosticFieldsOfACondition(t *testing.T) {
	// message carries the scenario author's own assert error_message. It is what
	// assignment_events records as the reason a team's environment failed, and
	// the previous system's worst incident was ten hours of a stuck competition
	// with every failure message NULL. Losing this field silently is not an
	// option.
	schema := contractSchema(t, loadContract(t), "Condition")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "Condition must declare properties")

	for _, field := range []string{"type", "status", "reason", "message", "failed_checks"} {
		_, found := properties[field]
		require.Truef(t, found, "Condition is missing field %s", field)
	}
}

func TestSysboxContractDeclaresSensitiveApplyInputs(t *testing.T) {
	document := loadContract(t)
	schema := contractSchema(t, document, "ApplyRequest")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "ApplyRequest must declare properties")

	inputs, ok := properties["inputs"].(map[string]any)
	require.True(t, ok, "ApplyRequest must carry inputs; canary injection depends on it")

	// The marker is the point of the field: it is what tells sysbox this value
	// may not reach the state backend, topology outputs, run logs or audit
	// records. Asserting only that "inputs" exists would leave the contract
	// green after someone deletes the marker.
	require.Equal(t, true, inputs["x-cyberfield-sensitive"],
		"ApplyRequest.inputs must be marked x-cyberfield-sensitive")
}

func contractEnum(t *testing.T, document map[string]any, schemaName string) []string {
	t.Helper()
	schema := contractSchema(t, document, schemaName)
	values, ok := schema["enum"].([]any)
	require.Truef(t, ok, "%s must be an enum", schemaName)

	result := make([]string, 0, len(values))
	for _, value := range values {
		text, isText := value.(string)
		require.Truef(t, isText, "%s enum values must be strings, got %T", schemaName, value)
		result = append(result, text)
	}
	return result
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

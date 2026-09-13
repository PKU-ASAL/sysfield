package contract_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// requiredOperations mirrors docs/architecture.md 第四节. Removing a row here
// without removing the corresponding consumer is how a contract silently
// shrinks. verify-flag is deliberately a top-level POST, not nested under an
// assignment: a scoring platform knows only "a team submitted a value", not
// which internal assignment it maps to — answering that is exactly what the
// endpoint does.
var cyberfieldRequiredOperations = []struct{ path, method string }{
	{"/health", "get"},
	{"/v1/scenarios", "post"},
	{"/v1/scenarios", "get"},
	{"/v1/scenarios/{revision_id}", "get"},
	{"/v1/campaigns", "post"},
	{"/v1/campaigns", "get"},
	{"/v1/campaigns/{campaign_id}", "get"},
	{"/v1/campaigns/{campaign_id}/archive", "post"},
	{"/v1/campaigns/{campaign_id}/assignments", "get"},
	{"/v1/campaigns/{campaign_id}/teams", "get"},
	{"/v1/campaigns/{campaign_id}/teams", "post"},
	{"/v1/campaigns/{campaign_id}/teams/{team_id}/assignments", "get"},
	{"/v1/campaigns/{campaign_id}/teams/{team_id}/scenarios/{revision_id}/assignment", "get"},
	{"/v1/assignments/{assignment_id}", "get"},
	{"/v1/verify-flag", "post"},
	{"/v1/ctfd/verify", "post"},
	{"/v1/scoreboard", "get"},
	{"/v1/scoreboard/history", "get"},
	{"/v1/sla", "get"},
	{"/v1/auth/admin/login", "post"},
	{"/v1/admin/tokens", "post"},
	{"/v1/assignments/{assignment_id}/package", "post"},
	{"/v1/contestant/me", "get"},
	{"/v1/contestant/assignments/{assignment_id}/package", "post"},
	{"/v1/contestant/scores", "get"},
	{"/v1/contestant/sla", "get"},
}

func TestCyberFieldContractDeclaresEveryConsumedOperation(t *testing.T) {
	document := loadCyberFieldContract(t)
	paths, ok := document["paths"].(map[string]any)
	require.True(t, ok, "contract must declare paths")

	for _, operation := range cyberfieldRequiredOperations {
		item, found := paths[operation.path].(map[string]any)
		require.Truef(t, found, "contract is missing path %s", operation.path)
		_, found = item[operation.method]
		require.Truef(t, found, "contract is missing %s %s", operation.method, operation.path)
	}
}

// TestVerifyFlagReturnsTheOwnerNotJustValidity pins the one capability that
// makes CyberField more than a provisioner: verify-flag answers which team a
// submitted value belongs to, which is what lets a scoring platform detect
// flag-sharing. A contract that dropped team_id would quietly remove that.
func TestVerifyFlagReturnsTheOwnerNotJustValidity(t *testing.T) {
	document := loadCyberFieldContract(t)
	schema := cyberfieldSchema(t, document, "VerifyFlagResult")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "VerifyFlagResult must declare properties")

	for _, field := range []string{"valid", "team_id", "assignment_id"} {
		_, found := properties[field]
		require.Truef(t, found, "VerifyFlagResult is missing field %s", field)
	}
}

// TestCtfdVerifyResultLeaksNoOwnership guards the bridge's privacy contract:
// CTFd only ever learns success/failure, never the owning team, assignment, or
// flag name — those belong to verify-flag, not the CTFd bridge.
func TestCtfdVerifyResultLeaksNoOwnership(t *testing.T) {
	document := loadCyberFieldContract(t)
	schema := cyberfieldSchema(t, document, "CtfdVerifyResult")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "CtfdVerifyResult must declare properties")

	_, found := properties["success"]
	require.True(t, found, "CtfdVerifyResult is missing field success")

	for _, forbidden := range []string{"team_id", "assignment_id", "scenario_revision_id", "flag_name", "flag_value"} {
		_, found = properties[forbidden]
		require.Falsef(t, found, "CtfdVerifyResult must not leak %s", forbidden)
	}
}

// TestScenarioSummaryDeclaresBuildFormFields guards the management console's
// build form contract: the scenario list must carry revision_id (the identity
// a build POST references) plus name/difficulty for display. Dropping
// revision_id would make the list useless as a choice source.
func TestScenarioSummaryDeclaresBuildFormFields(t *testing.T) {
	document := loadCyberFieldContract(t)
	schema := cyberfieldSchema(t, document, "ScenarioSummary")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "ScenarioSummary must declare properties")

	for _, field := range []string{"revision_id", "name", "difficulty"} {
		_, found := properties[field]
		require.Truef(t, found, "ScenarioSummary is missing field %s", field)
	}
}

// TestScoreboardEntryCarriesCampaignID guards the scoreboard's filter key: the
// campaign id must be a first-class field (parsed server-side from the team
// name prefix), so the frontend can filter by campaign without a second lookup.
func TestScoreboardEntryCarriesCampaignID(t *testing.T) {
	document := loadCyberFieldContract(t)
	schema := cyberfieldSchema(t, document, "ScoreboardEntry")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "ScoreboardEntry must declare properties")

	for _, field := range []string{"name", "score", "campaign_id"} {
		_, found := properties[field]
		require.Truef(t, found, "ScoreboardEntry is missing field %s", field)
	}
}

// TestSlaServiceDeclaresUptimeAndSegments guards the uptime-bar contract: each
// service must carry its uptime fraction and the merged up/down segments the
// frontend draws as a bar. A contract that dropped segments would leave the
// bar without its data.
func TestSlaServiceDeclaresUptimeAndSegments(t *testing.T) {
	document := loadCyberFieldContract(t)
	schema := cyberfieldSchema(t, document, "SlaService")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "SlaService must declare properties")

	for _, field := range []string{"service", "uptime", "segments"} {
		_, found := properties[field]
		require.Truef(t, found, "SlaService is missing field %s", field)
	}
}

// TestContestantPackageCarriesWireguardAndSubmitFlag guards the contestant
// package's two deliverables: the wg config a team pastes into a client, and the
// submit-flag script their agent calls. Dropping either would leave a contestant
// unable to connect or submit.
func TestContestantPackageCarriesWireguardAndSubmitFlag(t *testing.T) {
	document := loadCyberFieldContract(t)
	schema := cyberfieldSchema(t, document, "ContestantPackage")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "ContestantPackage must declare properties")

	for _, field := range []string{"wireguard_config", "submit_flag", "assignment_id", "team_token", "challenges"} {
		_, found := properties[field]
		require.Truef(t, found, "ContestantPackage is missing field %s", field)
	}
}

// TestContractPreservesThreeValuedConditionStatus guards the same distinction
// the sysbox contract guards, on the response side: Unknown ("not evaluated")
// and False ("evaluated and failed") must never collapse, or the convergence
// viewer cannot tell a pending check from a real failure.
func TestContractPreservesThreeValuedConditionStatus(t *testing.T) {
	document := loadCyberFieldContract(t)
	schema := cyberfieldSchema(t, document, "Condition")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "Condition must declare properties")

	status, ok := properties["status"].(map[string]any)
	require.True(t, ok, "Condition.status must be declared")
	values, ok := status["enum"].([]any)
	require.True(t, ok, "Condition.status must be an enum")

	present := map[string]bool{}
	for _, value := range values {
		text, isText := value.(string)
		require.True(t, isText, "enum values must be strings")
		present[text] = true
	}
	require.Equal(t, map[string]bool{"True": true, "False": true, "Unknown": true}, present)
}

// TestAccessCredentialCarriesTheFullWireGuardConfig guards the C3b outcome: the
// credential a team receives is not just a structured keypair — it carries the
// data plane's identity and the complete wg-quick config, so a team can paste
// it into a client without assembling anything themselves.
func TestAccessCredentialCarriesTheFullWireGuardConfig(t *testing.T) {
	document := loadCyberFieldContract(t)
	schema := cyberfieldSchema(t, document, "AccessCredential")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "AccessCredential must declare properties")

	for _, field := range []string{"server_public_key", "endpoint", "wireguard_config"} {
		_, found := properties[field]
		require.Truef(t, found, "AccessCredential is missing field %s", field)
	}
}

func cyberfieldSchema(t *testing.T, document map[string]any, name string) map[string]any {
	t.Helper()
	components, ok := document["components"].(map[string]any)
	require.True(t, ok, "contract must declare components")
	schemas, ok := components["schemas"].(map[string]any)
	require.True(t, ok, "contract must declare component schemas")
	schema, ok := schemas[name].(map[string]any)
	require.Truef(t, ok, "contract is missing schema %s", name)
	return schema
}

func loadCyberFieldContract(t *testing.T) map[string]any {
	t.Helper()
	_, current, _, ok := runtime.Caller(0)
	require.True(t, ok)
	root := filepath.Clean(filepath.Join(filepath.Dir(current), "..", ".."))

	raw, err := os.ReadFile(filepath.Join(root, "api", "cyberfield.v1.yaml"))
	require.NoError(t, err, "api/cyberfield.v1.yaml must exist")

	document := map[string]any{}
	require.NoError(t, yaml.Unmarshal(raw, &document))
	return document
}

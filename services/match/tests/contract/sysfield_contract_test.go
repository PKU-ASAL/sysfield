package contract_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// requiredOperations mirrors docs/concepts/architecture.md 第四节. Removing a row here
// without removing the corresponding consumer is how a contract silently
// shrinks. verify-flag is deliberately a top-level POST, not nested under an
// assignment: a scoring platform knows only "a team submitted a value", not
// which internal assignment it maps to — answering that is exactly what the
// endpoint does.
var sysfieldRequiredOperations = []struct{ path, method string }{
	{"/health", "get"},
	{"/v1/platform/observation-health", "get"},
	{"/auth/local/register", "post"},
	{"/v1/platform/registration-invitations", "post"},
	{"/ready", "get"},
	{"/v1/platform/instance", "get"},
	{"/v1/scenarios", "post"},
	{"/v1/scenarios", "delete"},
	{"/v1/scenarios", "get"},
	{"/v1/scenarios/{revision_id}", "get"},
	{"/v1/campaigns", "post"},
	{"/v1/campaigns", "get"},
	{"/v1/campaigns/{campaign_id}", "get"},
	{"/v1/campaigns/{campaign_id}/scenarios", "put"},
	{"/v1/campaigns/{campaign_id}/scenarios/import", "post"},
	{"/v1/campaigns/{campaign_id}/scenarios/retire", "post"},
	{"/v1/campaigns/{campaign_id}/archive", "post"},
	{"/v1/campaigns/{campaign_id}/assignments", "get"},
	{"/v1/campaigns/{campaign_id}/matches", "get"},
	{"/v1/campaigns/{campaign_id}/matches", "post"},
	{"/v1/campaigns/{campaign_id}/matches/{match_id}/observer", "post"},
	{"/v1/campaigns/{campaign_id}/matches/{match_id}/observer", "delete"},
	{"/v1/campaigns/{campaign_id}/teams", "get"},
	{"/v1/campaigns/{campaign_id}/teams", "post"},
	{"/v1/campaigns/{campaign_id}/teams/import/preview", "post"},
	{"/v1/campaigns/{campaign_id}/teams/{team_id}/assignments", "get"},
	{"/v1/assignments/{assignment_id}", "get"},
	{"/v1/verify-flag", "post"},
	{"/v1/credentials", "post"},
	{"/v1/credentials", "get"},
	{"/v1/contestant/assignments/{assignment_id}/submit", "post"},
	{"/v1/scoreboard", "get"},
	{"/v1/scoreboard/history", "get"},
	{"/v1/sla", "get"},
	{"/v1/assignments/{assignment_id}/provision", "post"},
	{"/v1/assignments/{assignment_id}/package", "get"},
	{"/v1/contestant/me", "get"},
	{"/v1/contestant/assignments/{assignment_id}/provision", "post"},
	{"/v1/contestant/assignments/{assignment_id}/package", "get"},
	{"/v1/contestant/portal-package", "post"},
	{"/v1/contestant/scores", "get"},
	{"/v1/contestant/sla", "get"},
}

func TestSysfieldContractDeclaresEveryConsumedOperation(t *testing.T) {
	document := loadsysfieldContract(t)
	paths, ok := document["paths"].(map[string]any)
	require.True(t, ok, "contract must declare paths")

	for _, operation := range sysfieldRequiredOperations {
		item, found := paths[operation.path].(map[string]any)
		require.Truef(t, found, "contract is missing path %s", operation.path)
		_, found = item[operation.method]
		require.Truef(t, found, "contract is missing %s %s", operation.method, operation.path)
	}
}

// TestVerifyFlagReturnsTheOwnerNotJustValidity pins the one capability that
// makes sysfield more than a provisioner: verify-flag answers which team a
// submitted value belongs to, which is what lets a scoring platform detect
// flag-sharing. A contract that dropped team_id would quietly remove that.
func TestVerifyFlagReturnsTheOwnerNotJustValidity(t *testing.T) {
	document := loadsysfieldContract(t)
	schema := sysfieldSchema(t, document, "VerifyFlagResult")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "VerifyFlagResult must declare properties")

	for _, field := range []string{"valid", "team_id", "assignment_id"} {
		_, found := properties[field]
		require.Truef(t, found, "VerifyFlagResult is missing field %s", field)
	}
}

// TestScenarioSummaryDeclaresBuildFormFields guards the management console's
// build form contract: the scenario list must carry revision_id (the identity
// a build POST references) plus name/difficulty for display. Dropping
// revision_id would make the list useless as a choice source.
func TestScenarioSummaryDeclaresBuildFormFields(t *testing.T) {
	document := loadsysfieldContract(t)
	schema := sysfieldSchema(t, document, "ScenarioSummary")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "ScenarioSummary must declare properties")

	for _, field := range []string{"revision_id", "name", "difficulty", "substrate", "published_at"} {
		_, found := properties[field]
		require.Truef(t, found, "ScenarioSummary is missing field %s", field)
	}
}

// TestScoreboardEntryCarriesCampaignID guards the scoreboard's filter key: the
// campaign id must be a first-class field (parsed server-side from the team
// name prefix), so the frontend can filter by campaign without a second lookup.
func TestScoreboardEntryCarriesCampaignID(t *testing.T) {
	document := loadsysfieldContract(t)
	schema := sysfieldSchema(t, document, "ScoreboardEntry")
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
	document := loadsysfieldContract(t)
	schema := sysfieldSchema(t, document, "SlaService")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "SlaService must declare properties")

	for _, field := range []string{"service", "uptime", "segments"} {
		_, found := properties[field]
		require.Truef(t, found, "SlaService is missing field %s", field)
	}
}

// User downloads carry only task/profile files; scoring tokens stay internal.
func TestContestantPackageCarriesUserFilesOnly(t *testing.T) {
	document := loadsysfieldContract(t)
	schema := sysfieldSchema(t, document, "ContestantPackage")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "ContestantPackage must declare properties")

	for _, field := range []string{"wireguard_config", "agents_md", "bundle_zip_base64", "assignment_id"} {
		_, found := properties[field]
		require.Truef(t, found, "ContestantPackage is missing field %s", field)
	}
	for _, field := range []string{"team_token", "contestant_token", "submit_flag"} {
		_, found := properties[field]
		require.False(t, found)
	}
}

// TestContractPreservesThreeValuedConditionStatus guards the same distinction
// the sysbox contract guards, on the response side: Unknown ("not evaluated")
// and False ("evaluated and failed") must never collapse, or the convergence
// viewer cannot tell a pending check from a real failure.
func TestContractPreservesThreeValuedConditionStatus(t *testing.T) {
	document := loadsysfieldContract(t)
	schema := sysfieldSchema(t, document, "Condition")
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
	document := loadsysfieldContract(t)
	schema := sysfieldSchema(t, document, "AccessCredential")
	properties, ok := schema["properties"].(map[string]any)
	require.True(t, ok, "AccessCredential must declare properties")

	for _, field := range []string{"server_public_key", "endpoint", "wireguard_config"} {
		_, found := properties[field]
		require.Truef(t, found, "AccessCredential is missing field %s", field)
	}
}

func sysfieldSchema(t *testing.T, document map[string]any, name string) map[string]any {
	t.Helper()
	components, ok := document["components"].(map[string]any)
	require.True(t, ok, "contract must declare components")
	schemas, ok := components["schemas"].(map[string]any)
	require.True(t, ok, "contract must declare component schemas")
	schema, ok := schemas[name].(map[string]any)
	require.Truef(t, ok, "contract is missing schema %s", name)
	return schema
}

func loadsysfieldContract(t *testing.T) map[string]any {
	t.Helper()
	_, current, _, ok := runtime.Caller(0)
	require.True(t, ok)
	root := filepath.Clean(filepath.Join(filepath.Dir(current), "..", ".."))

	raw, err := os.ReadFile(filepath.Join(root, "api", "sysfield.v1.yaml"))
	require.NoError(t, err, "api/sysfield.v1.yaml must exist")

	document := map[string]any{}
	require.NoError(t, yaml.Unmarshal(raw, &document))
	return document
}

func TestCampaignScenarioOrdinalsAreResponseOnly(t *testing.T) {
	document := loadsysfieldContract(t)
	scenario := sysfieldSchema(t, document, "CampaignScenario")
	properties := scenario["properties"].(map[string]any)
	require.Equal(t, true, properties["ordinal"].(map[string]any)["readOnly"])
	require.NotContains(t, scenario["required"], "ordinal")
	detail := sysfieldSchema(t, document, "CampaignDetail")
	retired := detail["properties"].(map[string]any)["retired_scenarios"].(map[string]any)["items"].(map[string]any)
	require.Contains(t, retired["required"], "ordinal")
	require.Equal(t, true, retired["properties"].(map[string]any)["ordinal"].(map[string]any)["readOnly"])
}

func TestSubmissionHistoryContract(t *testing.T) {
	document := loadsysfieldContract(t)
	paths := document["paths"].(map[string]any)
	operation := paths["/v1/contestant/assignments/{assignment_id}/submissions"].(map[string]any)["get"].(map[string]any)
	response := operation["responses"].(map[string]any)["200"].(map[string]any)
	schema := response["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
	require.ElementsMatch(t, []any{"items", "complete_since"}, schema["required"])
	props := schema["properties"].(map[string]any)
	items := props["items"].(map[string]any)
	require.EqualValues(t, 20, items["maxItems"])
	fields := items["items"].(map[string]any)["properties"].(map[string]any)
	require.ElementsMatch(t, []any{"correct", "incorrect", "already_solved"}, fields["status"].(map[string]any)["enum"])
	for _, secret := range []string{"flag", "digest", "objective_key"} {
		require.NotContains(t, fields, secret)
	}
}

func TestContestantPortalOperationsDeclareApiToken(t *testing.T) {
	document := loadsysfieldContract(t)
	paths := document["paths"].(map[string]any)
	global := securitySchemeNames(t, document["security"])

	for _, operation := range []struct{ path, method string }{
		{"/v1/contestant/campaigns/{campaign_id}/announcements", "get"},
		{"/v1/contestant/me", "get"},
		{"/v1/contestant/scores", "get"},
		{"/v1/contestant/sla", "get"},
		{"/v1/contestant/scoreboard/snapshot", "get"},
		{"/v1/contestant/scoreboard", "get"},
		{"/v1/contestant/scoreboard/history", "get"},
		{"/v1/contestant/b-score/snapshot", "get"},
		{"/v1/contestant/assignments/{assignment_id}/activate", "post"},
		{"/v1/contestant/assignments/{assignment_id}/package", "get"},
		{"/v1/contestant/assignments/{assignment_id}/provision", "post"},
		{"/v1/contestant/assignments/{assignment_id}/submit", "post"},
		{"/v1/contestant/assignments/{assignment_id}/progress", "get"},
		{"/v1/contestant/assignments/{assignment_id}/submissions", "get"},
		{"/v1/assignments/{assignment_id}/reset", "post"},
	} {
		item, ok := paths[operation.path].(map[string]any)
		require.Truef(t, ok, "contract is missing path %s", operation.path)
		op, ok := item[operation.method].(map[string]any)
		require.Truef(t, ok, "contract is missing %s %s", operation.method, operation.path)
		schemes := global
		if raw, exists := op["security"]; exists {
			schemes = securitySchemeNames(t, raw)
		}
		require.Truef(t, schemes["ApiToken"], "%s %s must allow ApiToken", operation.method, operation.path)
	}

	item, ok := paths["/v1/contestant/portal-package"].(map[string]any)
	require.True(t, ok, "contract is missing the portal package path")
	op, ok := item["post"].(map[string]any)
	require.True(t, ok, "contract is missing POST /v1/contestant/portal-package")
	schemes := securitySchemeNames(t, op["security"])
	require.False(t, schemes["ApiToken"], "a portal credential must not mint another portal credential")
}

func securitySchemeNames(t *testing.T, raw any) map[string]bool {
	t.Helper()
	entries, ok := raw.([]any)
	require.True(t, ok, "security must be a list")
	names := map[string]bool{}
	for _, entry := range entries {
		values, ok := entry.(map[string]any)
		require.True(t, ok, "security entry must be an object")
		for name := range values {
			names[name] = true
		}
	}
	return names
}

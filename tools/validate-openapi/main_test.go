package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestValidateAcceptsCyberFieldContract(t *testing.T) {
	require.NoError(t, validate(filepath.Join("..", "..", "docs", "schemas", "openapi.yaml")))
}

func TestValidateRejectsMissingRequiredPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "openapi.yaml")
	require.NoError(t, os.WriteFile(path, []byte("openapi: 3.1.0\ninfo: {title: test, version: v1}\npaths: {}\ncomponents: {schemas: {}}\n"), 0o600))
	require.ErrorContains(t, validate(path), "/v1/health")
}

func TestValidateRejectsMissingRequiredResponsesAndBodyLimit(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "schemas", "openapi.yaml"))
	require.NoError(t, err)

	tests := []struct {
		name        string
		old         string
		new         string
		wantMessage string
	}{
		{"publish 413", "        \"413\":\n          $ref: \"#/components/responses/RequestTooLarge\"\n", "", "413"},
		{"publish 415", "        \"415\":\n          $ref: \"#/components/responses/UnsupportedMediaType\"\n", "", "415"},
		{"list 500", "        \"500\":\n          $ref: \"#/components/responses/InternalError\"\n", "", "500"},
		{"body limit", "        description: Request body is limited to 2097152 bytes (2 MiB).\n", "", "2097152 bytes"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			modified := strings.Replace(string(data), test.old, test.new, 1)
			require.NotEqual(t, string(data), modified, "fixture marker must exist")
			path := filepath.Join(t.TempDir(), "openapi.yaml")
			require.NoError(t, os.WriteFile(path, []byte(modified), 0o600))
			require.ErrorContains(t, validate(path), test.wantMessage)
		})
	}
}

func TestValidateRejectsMissingAdminSecurity(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "schemas", "openapi.yaml"))
	require.NoError(t, err)

	modified := strings.Replace(
		string(data),
		"      operationId: publishScenarioRevision\n      security: [{AdminBearer: []}]\n",
		"      operationId: publishScenarioRevision\n",
		1,
	)
	require.NotEqual(t, string(data), modified, "fixture marker must exist")
	path := filepath.Join(t.TempDir(), "openapi.yaml")
	require.NoError(t, os.WriteFile(path, []byte(modified), 0o600))
	require.ErrorContains(t, validate(path), "AdminBearer")
}

func TestValidateRejectsAnonymousAdminSecurityAlternative(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "schemas", "openapi.yaml"))
	require.NoError(t, err)
	modified := strings.Replace(
		string(data),
		"      operationId: publishScenarioRevision\n      security: [{AdminBearer: []}]\n",
		"      operationId: publishScenarioRevision\n      security: [{}, {AdminBearer: []}]\n",
		1,
	)
	require.NotEqual(t, string(data), modified, "fixture marker must exist")
	path := filepath.Join(t.TempDir(), "openapi.yaml")
	require.NoError(t, os.WriteFile(path, []byte(modified), 0o600))
	require.ErrorContains(t, validate(path), "AdminBearer")
}

func TestRequiredContractIncludesLowLevelAdminAndPOSTProfileOperations(t *testing.T) {
	required := map[string]bool{}
	for _, operation := range requiredOperations {
		required[operation.method+" "+operation.path] = true
	}
	for _, operation := range []string{
		"post /v1/sandboxes/{sandbox}/destroy",
		"post /v1/sandboxes/{sandbox}/destroy/retry",
		"post /v1/sandboxes/{sandbox}/access-leases",
		"get /v1/access-leases/{lease}",
		"post /v1/access-leases/{lease}/revoke",
		"post /v1/access-leases/{lease}/profile",
		"get /v1/access-leases/{lease}/profile/{token}",
		"post /v1/connections/{connection}/profile",
	} {
		require.True(t, required[operation], "validator must require %s", operation)
	}

	admin := map[string]bool{}
	for _, operation := range requiredAdminOperations {
		admin[operation.method+" "+operation.path] = true
	}
	for _, operation := range []string{
		"post /v1/sandboxes/{sandbox}/destroy",
		"post /v1/sandboxes/{sandbox}/destroy/retry",
		"post /v1/sandboxes/{sandbox}/access-leases",
		"get /v1/access-leases/{lease}",
		"post /v1/access-leases/{lease}/revoke",
		"post /v1/access-leases/{lease}/profile",
		"get /v1/access-leases/{lease}/profile/{token}",
	} {
		require.True(t, admin[operation], "validator must require AdminBearer on %s", operation)
	}
}

func TestValidateRejectsInvalidConnectionWithProfileTokenSchema(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "schemas", "openapi.yaml"))
	require.NoError(t, err)
	modified := strings.Replace(
		string(data),
		"      required: [id, assignment_id, sandbox_id, state, expires_at, profile_token]\n",
		"      required: [id, assignment_id, sandbox_id, state, expires_at]\n",
		1,
	)
	require.NotEqual(t, string(data), modified, "fixture marker must exist")
	path := filepath.Join(t.TempDir(), "openapi.yaml")
	require.NoError(t, os.WriteFile(path, []byte(modified), 0o600))
	require.ErrorContains(t, validate(path), "ConnectionWithProfileToken")
}

func TestValidateRejectsMissingLowLevelAdminSecurity(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "schemas", "openapi.yaml"))
	require.NoError(t, err)
	modified := strings.Replace(
		string(data),
		"      operationId: destroySandbox\n      security: [{AdminBearer: []}]\n",
		"      operationId: destroySandbox\n",
		1,
	)
	require.NotEqual(t, string(data), modified, "fixture marker must exist")
	path := filepath.Join(t.TempDir(), "openapi.yaml")
	require.NoError(t, os.WriteFile(path, []byte(modified), 0o600))
	require.ErrorContains(t, validate(path), "AdminBearer")
}

func TestValidateEnforcesPOSTHeaderProfileContractAndDeprecatedGET(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "docs", "schemas", "openapi.yaml"))
	require.NoError(t, err)
	tests := []struct {
		name, old, replacement, want string
	}{
		{
			name:        "post token header",
			old:         "        - {$ref: \"#/components/parameters/ProfileTokenHeader\"}\n",
			replacement: "        - {$ref: \"#/components/parameters/ProfileTokenPath\"}\n",
			want:        "ProfileTokenHeader",
		},
		{
			name:        "legacy get deprecated",
			old:         "      operationId: downloadConnectionProfileLegacy\n      deprecated: true\n",
			replacement: "      operationId: downloadConnectionProfileLegacy\n",
			want:        "deprecated",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			modified := strings.Replace(string(data), test.old, test.replacement, 1)
			require.NotEqual(t, string(data), modified, "fixture marker must exist")
			path := filepath.Join(t.TempDir(), "openapi.yaml")
			require.NoError(t, os.WriteFile(path, []byte(modified), 0o600))
			require.ErrorContains(t, validate(path), test.want)
		})
	}
}

func TestValidateRejectsMalformedStructuresWithoutPanicking(t *testing.T) {
	tests := []struct {
		name, document string
	}{
		{"scalar operation", "openapi: 3.1.0\ninfo: {title: test, version: v1}\npaths: {'/v1/health': {get: broken}}\ncomponents: {schemas: {}}\n"},
		{"scalar responses", "openapi: 3.1.0\ninfo: {title: test, version: v1}\npaths: {'/v1/health': {get: {responses: broken}}}\ncomponents: {schemas: {}}\n"},
		{"scalar schema", "openapi: 3.1.0\ninfo: {title: test, version: v1}\npaths: {'/v1/health': {get: {responses: {}}}, '/v1/scenarios/{scenario}/revisions': {post: {responses: {}}}, '/v1/scenario-revisions/{revision}/prepare': {post: {responses: {}}}, '/v1/sandboxes': {get: {responses: {}}}, '/v1/sandboxes/{sandbox}': {get: {responses: {}}}}\ncomponents: {schemas: {Error: broken}}\n"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "openapi.yaml")
			require.NoError(t, os.WriteFile(path, []byte(test.document), 0o600))
			require.NotPanics(t, func() { require.Error(t, validate(path)) })
		})
	}
}

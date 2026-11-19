package contract_test

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/generationquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These focused checks complement route parity and wire tests. They are not a
// replacement for a complete OpenAPI validator.
func TestHTTPContractResponseStructure(t *testing.T) {
	document := loadsysfieldContract(t)
	paths := document["paths"].(map[string]any)
	for path, raw := range paths {
		for method, value := range raw.(map[string]any) {
			if !strings.Contains(" get post put patch delete head options ", " "+method+" ") {
				continue
			}
			t.Run(method+" "+path, func(t *testing.T) {
				op := value.(map[string]any)
				for status, rawResponse := range op["responses"].(map[string]any) {
					response := rawResponse.(map[string]any)
					for key := range response {
						if !strings.HasPrefix(key, "x-") {
							require.Contains(t, []string{"$ref", "description", "headers", "content", "links"}, key, "response %s: quote descriptions containing commas in YAML flow mappings", status)
						}
					}
					if response["$ref"] != nil {
						continue
					}
					require.IsType(t, "", response["description"])
					if strings.HasPrefix(status, "2") && status != "204" {
						content, ok := response["content"].(map[string]any)
						require.True(t, ok, "response %s needs a body contract", status)
						require.NotEmpty(t, content)
						for media, rawMedia := range content {
							require.NotEmpty(t, rawMedia.(map[string]any)["schema"], "response %s %s", status, media)
						}
					}
					if status == "204" {
						require.NotContains(t, response, "content", "204 cannot carry a body")
					}
				}
				for _, match := range regexp.MustCompile(`\{([^}]+)\}`).FindAllStringSubmatch(path, -1) {
					found := false
					params, _ := op["parameters"].([]any)
					for _, rawParam := range params {
						param := resolveContractObject(t, document, rawParam.(map[string]any))
						if param["in"] == "path" && param["name"] == match[1] {
							require.Equal(t, true, param["required"])
							found = true
						}
					}
					require.True(t, found, "missing required path parameter %s", match[1])
				}
			})
		}
	}
}

func resolveContractObject(t *testing.T, document, object map[string]any) map[string]any {
	t.Helper()
	if ref, ok := object["$ref"].(string); ok {
		require.True(t, strings.HasPrefix(ref, "#/"))
		var target any = document
		for _, part := range strings.Split(strings.TrimPrefix(ref, "#/"), "/") {
			target = target.(map[string]any)[part]
		}
		require.NotNil(t, target, "unresolved reference %s", ref)
		return target.(map[string]any)
	}
	return object
}

func TestBrowserStatusContracts(t *testing.T) {
	document := loadsysfieldContract(t)
	paths := document["paths"].(map[string]any)
	for _, tc := range []struct{ path, method, status string }{
		{"/auth/oauth/login", "get", "302"},
		{"/auth/oauth/callback", "get", "303"},
		{"/auth/logout", "post", "204"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			responses := paths[tc.path].(map[string]any)[tc.method].(map[string]any)["responses"].(map[string]any)
			require.Contains(t, responses, tc.status)
			require.NotContains(t, responses, "200")
			if strings.HasPrefix(tc.status, "3") {
				require.Contains(t, responses[tc.status].(map[string]any)["headers"], "Location")
			}
		})
	}
}

func TestOperationIDsArePresentAndUnique(t *testing.T) {
	seen := map[string]string{}
	for path, raw := range loadsysfieldContract(t)["paths"].(map[string]any) {
		for method, value := range raw.(map[string]any) {
			if !strings.Contains(" get post put patch delete head options ", " "+method+" ") {
				continue
			}
			op := method + " " + path
			id, _ := value.(map[string]any)["operationId"].(string)
			if !assert.NotEmpty(t, id, op) {
				continue
			}
			assert.NotContains(t, seen, id, "%s duplicates %s", op, seen[id])
			seen[id] = op
		}
	}
}

func TestSchemaKeywords(t *testing.T) {
	document := loadsysfieldContract(t)
	var check func(map[string]any, string)
	check = func(schema map[string]any, path string) {
		for key := range schema {
			if !strings.HasPrefix(key, "x-") {
				assert.Contains(t, strings.Fields("$ref title multipleOf maximum exclusiveMaximum minimum exclusiveMinimum maxLength minLength pattern maxItems minItems uniqueItems maxProperties minProperties required enum type allOf oneOf anyOf not items properties additionalProperties description format default nullable discriminator readOnly writeOnly xml externalDocs example deprecated"), key, path)
			}
		}
		if props, ok := schema["properties"].(map[string]any); ok {
			for name, property := range props {
				check(property.(map[string]any), path+"."+name)
			}
		}
		for _, key := range []string{"items", "additionalProperties", "not"} {
			if child, ok := schema[key].(map[string]any); ok {
				check(child, path+"."+key)
			}
		}
		for _, key := range []string{"allOf", "oneOf", "anyOf"} {
			if children, ok := schema[key].([]any); ok {
				for _, child := range children {
					check(child.(map[string]any), path+"."+key)
				}
			}
		}
	}
	for name, raw := range document["components"].(map[string]any)["schemas"].(map[string]any) {
		check(raw.(map[string]any), name)
	}
	var visit func(any, string)
	visit = func(value any, path string) {
		switch object := value.(type) {
		case map[string]any:
			for key, child := range object {
				if key == "schema" {
					check(child.(map[string]any), path)
				} else {
					visit(child, path+"."+key)
				}
			}
		case []any:
			for _, child := range object {
				visit(child, path)
			}
		}
	}
	visit(document["paths"], "paths")
}

func TestBrowserAndCredentialWireSchemas(t *testing.T) {
	document := loadsysfieldContract(t)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	principal := identity.Principal{Kind: identity.Service, SubjectID: "analysis", Scopes: []string{"analysis:observations:read"}, Bounds: identity.Bounds{CampaignID: "c", TeamID: "t", AssignmentID: "a", Generation: 1}}
	for name, value := range map[string]any{
		"PlatformUser":          browserauth.User{ID: "u", StudentID: "s", Name: "User", Email: "user@example.test", Role: "contestant", Status: "approved", PasswordAccount: true},
		"BrowserMembership":     browserauth.Membership{CampaignID: "c", CampaignName: "Campaign", TeamID: "t", TeamName: "Team", State: "open", WaitingForPairing: true},
		"CredentialPrincipal":   principal,
		"Credential":            credentials.Token{ID: "id", Name: "analysis", Principal: principal, ExpiresAt: now, CreatedAt: now, RevokedAt: &now},
		"TeamInvitation":        enrollment.Invitation{CampaignID: "c", TeamID: "t", Name: "Team", ExpiresAt: now},
		"ObservationGeneration": generationquery.Generation{AssignmentID: "a", Generation: 1, StartedAt: now, EndedAt: &now, Topology: "topology", Released: true},
	} {
		t.Run(name, func(t *testing.T) {
			encoded, err := json.Marshal(value)
			require.NoError(t, err)
			var wire any
			require.NoError(t, json.Unmarshal(encoded, &wire))
			assertDocumentedWire(t, document, sysfieldSchema(t, document, name), wire, name)
		})
	}
}

func assertDocumentedWire(t *testing.T, document, schema map[string]any, wire any, path string) {
	t.Helper()
	schema = resolveContractObject(t, document, schema)
	if object, ok := wire.(map[string]any); ok {
		properties, ok := schema["properties"].(map[string]any)
		require.True(t, ok, "%s must describe its fields", path)
		for key, value := range object {
			require.Contains(t, properties, key, path)
			assertDocumentedWire(t, document, properties[key].(map[string]any), value, path+"."+key)
		}
		if required, ok := schema["required"].([]any); ok {
			for _, key := range required {
				require.Contains(t, object, key, path)
			}
		}
	}
}

func TestRetiredHTTPRoutesAreAbsent(t *testing.T) {
	source, err := os.ReadFile("../../internal/adapter/httpapi/server.go")
	require.NoError(t, err)
	paths := loadsysfieldContract(t)["paths"].(map[string]any)
	for _, path := range []string{"/auth/oauth/join", "/v1/campaigns/{campaign_id}/teams/{team_id}/scenarios/{revision_id}/assignment"} {
		require.NotContains(t, string(source), fmt.Sprintf(" %s\"", path))
		require.NotContains(t, paths, path)
	}
}

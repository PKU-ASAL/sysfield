package sysbox

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"
)

// compatRulesPath is the single structured declaration shared by Go startup
// admission, the Python upgrade precheck and the Sysbox OpenAPI capability
// schema. This test is the consumer contract: changing capabilities.go without
// updating the declaration (or the reverse) fails here.
const compatRulesPath = "../../../api/sysbox-runtime-compat.v1.json"

type compatRules struct {
	FormatVersion        int            `json:"format_version"`
	Protocols            []string       `json:"protocols"`
	RequiredCapabilities map[string]any `json:"required_capabilities"`
	BlockingChecks       []string       `json:"blocking_checks"`
}

func loadCompatRules(t *testing.T) compatRules {
	t.Helper()
	raw, err := os.ReadFile(compatRulesPath)
	require.NoError(t, err)
	var rules compatRules
	require.NoError(t, json.Unmarshal(raw, &rules))
	require.Equal(t, 1, rules.FormatVersion)
	require.NotEmpty(t, rules.RequiredCapabilities)
	require.NotEmpty(t, rules.Protocols)
	return rules
}

func fullCapabilities() map[string]any {
	return map[string]any{
		"protocol":                 "sysbox-runtime-v1",
		"durable_apply":            true,
		"keyed_destroy":            true,
		"cleanup_inspection":       true,
		"single_api_execution":     true,
		"claim_replay":             true,
		"cleanup_receipt_protocol": 1,
		"run_error_protocol":       1,
	}
}

// TestCompatRulesMatchRuntimeGate proves every protocol and every required
// capability in the declaration is actually enforced by CheckRuntimeCapabilities,
// and that the declaration contains no capability the gate ignores.
func TestCompatRulesMatchRuntimeGate(t *testing.T) {
	rules := loadCompatRules(t)
	require.ElementsMatch(t, []string{"sysbox-runtime-v1", "sysfield-runtime-v1", "cyberfield-runtime-v1"}, rules.Protocols)

	for _, protocol := range rules.Protocols {
		protocol := protocol
		t.Run("protocol/"+protocol, func(t *testing.T) {
			caps := fullCapabilities()
			caps["protocol"] = protocol
			require.True(t, gateAccepts(t, caps), "declared protocol must be accepted")
		})
	}

	seen := map[string]bool{}
	for key, declared := range rules.RequiredCapabilities {
		key, declared := key, declared
		seen[key] = true
		t.Run("capability/"+key, func(t *testing.T) {
			caps := fullCapabilities()
			switch declared := declared.(type) {
			case bool:
				require.Equal(t, declared, caps[key], "declaration value must equal the verified capability value")
				caps[key] = false
			case float64:
				require.Equal(t, int(declared), caps[key], "declaration value must equal the verified capability value")
				caps[key] = 0
			default:
				t.Fatalf("unsupported declaration type for %s", key)
			}
			require.False(t, gateAccepts(t, caps), "gate must reject a missing %s", key)
		})
	}
	for key := range fullCapabilities() {
		if key == "protocol" {
			continue
		}
		require.True(t, seen[key], "gate capability %s is absent from the structured declaration", key)
	}

	// A declaration that still requires a capability after the gate stops
	// requiring it would pass this test only if the gate rejects the mutated
	// value. The loops above make both directions explicit.
}

func TestCompatRulesMatchOpenAPICapabilitySchema(t *testing.T) {
	rules := loadCompatRules(t)
	raw, err := os.ReadFile("../../../api/sysbox.v1.yaml")
	require.NoError(t, err)
	var contract struct {
		Paths map[string]struct {
			Get struct {
				Responses map[string]struct {
					Content map[string]struct {
						Schema struct {
							Required   []string       `yaml:"required"`
							Properties map[string]any `yaml:"properties"`
						} `yaml:"schema"`
					} `yaml:"content"`
				} `yaml:"responses"`
			} `yaml:"get"`
		} `yaml:"paths"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &contract))
	schema := contract.Paths["/v1/capabilities"].Get.Responses["200"].Content["application/json"].Schema
	require.NotNil(t, schema)

	properties := map[string]bool{}
	for name := range schema.Properties {
		if name != "protocol" {
			properties[name] = true
		}
	}
	for name := range rules.RequiredCapabilities {
		require.True(t, properties[name], "OpenAPI schema does not document %s", name)
	}
	for name := range properties {
		require.Contains(t, rules.RequiredCapabilities, name, "OpenAPI documents capability %s absent from the declaration", name)
	}
	require.ElementsMatch(t, withoutProtocol(schema.Required), keysOf(rules.RequiredCapabilities))

	var protocolSchema struct {
		Enum []string `yaml:"enum"`
	}
	rawProtocol, err := yaml.Marshal(schema.Properties["protocol"])
	require.NoError(t, err)
	require.NoError(t, yaml.Unmarshal(rawProtocol, &protocolSchema))
	require.ElementsMatch(t, rules.Protocols, protocolSchema.Enum)
}

func gateAccepts(t *testing.T, capabilities map[string]any) bool {
	t.Helper()
	body, err := json.Marshal(capabilities)
	require.NoError(t, err)
	client := protocolClient(t, func(r *http.Request) (*http.Response, error) {
		return protocolResponse(200, string(body)), nil
	})
	return client.CheckRuntimeCapabilities(t.Context()) == nil
}

func keysOf(values map[string]any) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}

func withoutProtocol(required []string) []string {
	keys := make([]string, 0, len(required))
	for _, key := range required {
		if key != "protocol" {
			keys = append(keys, key)
		}
	}
	return keys
}

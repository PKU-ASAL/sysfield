package scenarioverify

import (
	"testing"

	"github.com/stretchr/testify/require"
)

const validManifest = `version: 1
service_checks:
  - name: web-local
    node: web
    argv: [wget, -qO-, http://127.0.0.1:8080/health]
    expected_exit_code: 0
    timeout_seconds: 5
  - name: db-loopback
    node: db
    argv: [nc, -zvw2, 127.0.0.1, "5432"]
    expected_exit_code: 0
    timeout_seconds: 5
network_checks:
  - name: client-to-web
    source_node: client
    target_node: web
    target_service: web-local
    expectation: allow
    port: 8080
    path: /health
    timeout_seconds: 5
  - name: db-isolated
    source_node: client
    target_node: db
    target_service: db-loopback
    expectation: deny
    port: 5432
    path: /health
    timeout_seconds: 5
    deny_reason: connection_refused
  - name: db-local
    source_node: db
    target_node: db
    target_service: db-loopback
    expectation: allow
    port: 5432
    path: /health
    timeout_seconds: 5
`

func TestParseManifestStrictAndValidatesDeclaredNodes(t *testing.T) {
	manifest, err := ParseManifest([]byte(validManifest))
	require.NoError(t, err)
	require.Equal(t, 1, manifest.Version)
	require.Len(t, manifest.ServiceChecks, 2)
	require.Len(t, manifest.NetworkChecks, 3)
	require.NoError(t, manifest.ValidateNodes([]string{"client", "web", "db"}))

	err = manifest.ValidateNodes([]string{"client", "web"})
	require.ErrorIs(t, err, ErrInvalidManifest)
}

func TestParseManifestRejectsUnknownFieldsAndTrailingDocuments(t *testing.T) {
	for name, raw := range map[string]string{
		"unknown":  "version: 1\nservice_checks: []\nnetwork_checks: []\nextra: true\n",
		"trailing": "version: 1\nservice_checks: []\nnetwork_checks: []\n---\nversion: 1\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ParseManifest([]byte(raw))
			require.ErrorIs(t, err, ErrInvalidManifest)
		})
	}
}

func TestParseManifestRejectsAmbiguousOrUnboundedChecks(t *testing.T) {
	tests := map[string]string{
		"duplicate service name": `version: 1
service_checks:
- {name: same, node: web, argv: [true], expected_exit_code: 0, timeout_seconds: 5}
- {name: same, node: db, argv: [true], expected_exit_code: 0, timeout_seconds: 5}
network_checks: []
`,
		"deny without target service": `version: 1
service_checks: []
network_checks:
- {name: denied, source_node: client, target_node: db, expectation: deny, port: 80, path: /health, timeout_seconds: 5, deny_reason: timeout}
`,
		"deny without reason": `version: 1
service_checks:
- {name: db-local, node: db, argv: [true], expected_exit_code: 0, timeout_seconds: 5}
network_checks:
- {name: denied, source_node: client, target_node: db, target_service: db-local, expectation: deny, port: 80, path: /health, timeout_seconds: 5}
`,
		"arbitrary deny reason": `version: 1
service_checks:
- {name: db-local, node: db, argv: [true], expected_exit_code: 0, timeout_seconds: 5}
network_checks:
- {name: denied, source_node: client, target_node: db, target_service: db-local, expectation: deny, port: 80, path: /health, timeout_seconds: 5, deny_reason: policy-denied}
`,
		"legacy arbitrary argv": `version: 1
service_checks:
- {name: web-local, node: web, argv: [true], expected_exit_code: 0, timeout_seconds: 5}
network_checks:
- {name: allowed, source_node: client, target_node: web, target_service: web-local, expectation: allow, argv: [true], port: 80, path: /health, timeout_seconds: 5}
`,
		"bad expectation": `version: 1
service_checks:
- {name: web-local, node: web, argv: [true], expected_exit_code: 0, timeout_seconds: 5}
network_checks:
- {name: allowed, source_node: client, target_node: web, target_service: web-local, expectation: maybe, port: 80, path: /health, timeout_seconds: 5}
`,
		"invalid port": `version: 1
service_checks:
- {name: web-local, node: web, argv: [true], expected_exit_code: 0, timeout_seconds: 5}
network_checks:
- {name: allowed, source_node: client, target_node: web, target_service: web-local, expectation: allow, port: 0, path: /health, timeout_seconds: 5}
`,
		"unsafe path": `version: 1
service_checks:
- {name: web-local, node: web, argv: [true], expected_exit_code: 0, timeout_seconds: 5}
network_checks:
- {name: allowed, source_node: client, target_node: web, target_service: web-local, expectation: allow, port: 80, path: health, timeout_seconds: 5}
`,
		"query is not a path": `version: 1
service_checks:
- {name: web-local, node: web, argv: [true], expected_exit_code: 0, timeout_seconds: 5}
network_checks:
- {name: allowed, source_node: client, target_node: web, target_service: web-local, expectation: allow, port: 80, path: "/health?ready=1", timeout_seconds: 5}
`,
		"timeout too large": `version: 1
service_checks:
- {name: web-local, node: web, argv: [true], expected_exit_code: 0, timeout_seconds: 121}
network_checks: []
`,
	}
	for name, raw := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := ParseManifest([]byte(raw))
			require.ErrorIs(t, err, ErrInvalidManifest)
		})
	}
}

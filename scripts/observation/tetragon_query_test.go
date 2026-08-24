package observation_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTetragonQueryFiltersEventsBySandboxContainerMapping(t *testing.T) {
	dir := t.TempDir()
	mapping := filepath.Join(dir, "mapping.json")
	events := filepath.Join(dir, "events.jsonl")
	require.NoError(t, os.WriteFile(mapping, []byte(`{
  "sandbox_id": "sandbox-a",
  "generation": 3,
  "topology": "cf-sandbox-a-g3",
  "nodes": [
    {"id": "portal", "container_id": "abc123"},
    {"id": "records", "container_ids": ["def4567890"]}
  ]
}`), 0o600))
	require.NoError(t, os.WriteFile(events, []byte(strings.Join([]string{
		`{"process_exec":{"process":{"binary":"/bin/sh","container":{"id":"abc1239999"}}}}`,
		`{"process_exit":{"process":{"binary":"/usr/bin/python3","pod":{"container":{"id":"def4567890ffff"}}}}}`,
		`{"process_exec":{"process":{"binary":"/bin/other","container":{"id":"outside"}}}}`,
		`{"unrelated":true}`,
	}, "\n")+"\n"), 0o600))

	cmd := exec.Command("sh", "tetragon-query.sh", "--mapping", mapping, "--events", events)
	cmd.Dir = "."
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	require.Len(t, lines, 2)
	require.JSONEq(t, `{"process_exec":{"process":{"binary":"/bin/sh","container":{"id":"abc1239999"}}},"cyberfield":{"sandbox_id":"sandbox-a","generation":3,"topology":"cf-sandbox-a-g3","node_id":"portal","container_id":"abc123"}}`, lines[0])
	require.JSONEq(t, `{"process_exit":{"process":{"binary":"/usr/bin/python3","pod":{"container":{"id":"def4567890ffff"}}}},"cyberfield":{"sandbox_id":"sandbox-a","generation":3,"topology":"cf-sandbox-a-g3","node_id":"records","container_id":"def4567890"}}`, lines[1])
}

func TestTetragonQueryCanFilterOneNode(t *testing.T) {
	dir := t.TempDir()
	mapping := filepath.Join(dir, "mapping.json")
	events := filepath.Join(dir, "events.jsonl")
	require.NoError(t, os.WriteFile(mapping, []byte(`{"sandbox_id":"sandbox-a","generation":1,"topology":"cf-sandbox-a-g1","nodes":[{"id":"portal","container_id":"abc"},{"id":"records","container_id":"def"}]}`), 0o600))
	require.NoError(t, os.WriteFile(events, []byte(`{"process_exec":{"process":{"container":{"id":"abc999"}}}}
{"process_exec":{"process":{"container":{"id":"def999"}}}}
`), 0o600))

	cmd := exec.Command("sh", "tetragon-query.sh", "--mapping", mapping, "--events", events, "--node", "records")
	cmd.Dir = "."
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	lines := strings.Split(strings.TrimSpace(string(output)), "\n")
	require.Len(t, lines, 1)
	require.Contains(t, lines[0], `"node_id":"records"`)
}

func TestTetragonQueryRejectsMissingInputs(t *testing.T) {
	cmd := exec.Command("sh", "tetragon-query.sh")
	cmd.Dir = "."
	output, err := cmd.CombinedOutput()
	require.Error(t, err)
	require.Contains(t, string(output), "usage:")
}

func TestTetragonMapBuildsMappingFromCyberFieldAndSysbox(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "curl.log")
	installFakeCurl(t, dir, logPath, map[string]string{
		"/v1/admin/assignments":                        `{"assignments":[{"id":"assignment-a","team_id":"team-a","challenge_id":"challenge-a","sandbox_id":"sandbox-a","sandbox_generation":3}]}`,
		"/v1/sandboxes/sandbox-a":                      `{"id":"sandbox-a","revision_id":"revision-a","provider":"sysbox","generation":3,"state":"ready"}`,
		"/v1/admin/rooms/assignment-a":                 `{"topology":{"nodes":[{"id":"portal"},{"id":"records"}]}}`,
		"/v1/topologies/cf-sandbox-a-g3/nodes/portal":  `{"address":"sysbox_node.portal","resource_type":"sysbox_node","driver":"docker","schema_version":1,"status":"present","attributes":{"container_id":"abc123"}}`,
		"/v1/topologies/cf-sandbox-a-g3/nodes/records": `{"address":"sysbox_node.records","resource_type":"sysbox_node","driver":"docker","schema_version":1,"status":"present","attributes":{"runtime_id":"def456"}}`,
	})

	cmd := exec.Command("sh", "tetragon-map.sh", "--assignment", "assignment-a")
	cmd.Dir = "."
	cmd.Env = append(os.Environ(),
		"PATH="+dir+":"+os.Getenv("PATH"),
		"CYBERFIELD_API_URL=http://cyberfield.test",
		"CYBERFIELD_ADMIN_TOKEN=admin-token",
		"CYBERFIELD_SYSBOX_URL=http://sysbox.test",
		"CYBERFIELD_SYSBOX_TOKEN=sysbox-token",
	)
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	require.JSONEq(t, `{"assignment_id":"assignment-a","sandbox_id":"sandbox-a","generation":3,"topology":"cf-sandbox-a-g3","nodes":[{"id":"portal","container_id":"abc123"},{"id":"records","container_id":"def456"}]}`, string(output))
	logRaw, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(logRaw), "Authorization: Bearer admin-token")
	require.Contains(t, string(logRaw), "Authorization: Bearer sysbox-token")
}

func TestTetragonMapReportsMissingContainerIDs(t *testing.T) {
	dir := t.TempDir()
	installFakeCurl(t, dir, filepath.Join(dir, "curl.log"), map[string]string{
		"/v1/admin/assignments":                       `{"assignments":[{"id":"assignment-a","team_id":"team-a","challenge_id":"challenge-a","sandbox_id":"sandbox-a","sandbox_generation":1}]}`,
		"/v1/sandboxes/sandbox-a":                     `{"id":"sandbox-a","generation":1}`,
		"/v1/admin/rooms/assignment-a":                `{"topology":{"nodes":[{"id":"portal"}]}}`,
		"/v1/topologies/cf-sandbox-a-g1/nodes/portal": `{"address":"sysbox_node.portal","resource_type":"sysbox_node","driver":"docker","schema_version":1,"status":"present","attributes":{"primary_ip":"10.0.0.20"}}`,
	})

	cmd := exec.Command("sh", "tetragon-map.sh", "--assignment", "assignment-a")
	cmd.Dir = "."
	cmd.Env = append(os.Environ(),
		"PATH="+dir+":"+os.Getenv("PATH"),
		"CYBERFIELD_API_URL=http://cyberfield.test",
		"CYBERFIELD_ADMIN_TOKEN=admin-token",
		"CYBERFIELD_SYSBOX_URL=http://sysbox.test",
		"CYBERFIELD_SYSBOX_TOKEN=sysbox-token",
	)
	output, err := cmd.CombinedOutput()
	require.Error(t, err)
	require.Contains(t, string(output), "container id unavailable")
}

func installFakeCurl(t *testing.T, dir, logPath string, responses map[string]string) {
	t.Helper()
	responsePath := filepath.Join(dir, "responses.json")
	raw, err := os.Create(responsePath)
	require.NoError(t, err)
	require.NoError(t, jsonEncode(raw, responses))
	require.NoError(t, raw.Close())
	script := fmt.Sprintf(`#!/bin/sh
set -eu
url=
auth=
while [ "$#" -gt 0 ]; do
  case "$1" in
    -H)
      case "$2" in Authorization:*) auth=$2 ;; esac
      shift 2 ;;
    http://*)
      url=$1
      shift ;;
    *)
      shift ;;
  esac
done
printf '%%s\n' "$auth" >>%q
python3 - "$url" %q <<'PY'
import json, sys
from urllib.parse import urlparse
url, response_path = sys.argv[1], sys.argv[2]
path = urlparse(url).path
with open(response_path, 'r', encoding='utf-8') as stream:
    responses = json.load(stream)
if path not in responses:
    print('missing response for ' + path, file=sys.stderr)
    raise SystemExit(22)
print(responses[path])
PY
`, logPath, responsePath)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "curl"), []byte(script), 0o755))
}

func jsonEncode(file *os.File, value any) error {
	encoder := json.NewEncoder(file)
	return encoder.Encode(value)
}

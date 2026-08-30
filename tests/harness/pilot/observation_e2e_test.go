package pilot_test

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

func TestObservationE2EGateIsPartOfUnifiedPilotGate(t *testing.T) {
	script, err := os.ReadFile("observation-e2e.sh")
	require.NoError(t, err)
	require.Contains(t, string(script), "tetragon-map.sh")
	require.Contains(t, string(script), "tetragon-query.sh")
	require.Contains(t, string(script), "CYBERFIELD_OBSERVATION_EVENTS")
	require.Contains(t, string(script), "/v1/admin/assignments")

	makefile, err := os.ReadFile(filepath.Join("..", "..", "..", "Makefile"))
	require.NoError(t, err)
	require.Contains(t, string(makefile), "sh -n tests/harness/pilot/observation-e2e.sh")
	require.Contains(t, string(makefile), "sh tests/harness/pilot/observation-e2e.sh")
}

func TestObservationE2EGateCorrelatesExternalTetragonEvents(t *testing.T) {
	root := t.TempDir()
	envFile := filepath.Join(root, ".env")
	eventsFile := filepath.Join(root, "tetragon.jsonl")
	workDir := filepath.Join(root, "work")
	binDir := filepath.Join(root, "bin")
	require.NoError(t, os.MkdirAll(binDir, 0o700))
	require.NoError(t, os.WriteFile(envFile, []byte(strings.Join([]string{
		"CYBERFIELD_DEPLOYMENT_ID=test-deployment",
		"CYBERFIELD_API_URL=http://cyberfield.test",
		"CYBERFIELD_SYSBOX_URL=http://sysbox.test",
		"CYBERFIELD_SYSBOX_HOME=" + root,
	}, "\n")+"\n"), 0o600))
	secretsDir := filepath.Join(root, "secrets")
	require.NoError(t, os.MkdirAll(secretsDir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(secretsDir, "admin-token"), []byte("admin-token"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(secretsDir, "sysbox-token"), []byte("sysbox-token"), 0o600))
	require.NoError(t, os.WriteFile(eventsFile, []byte(`{"process_exec":{"process":{"container":{"id":"abc123ffff"}}}}
{"process_exec":{"process":{"container":{"id":"outside"}}}}
`), 0o600))
	installObservationGateFakeCurl(t, binDir, map[string]string{
		"/v1/admin/assignments":                           `{"assignments":[{"id":"assignment-a","team_id":"team-a","challenge_id":"challenge-a","sandbox_id":"sandbox-a","sandbox_generation":1}]}`,
		"/v1/admin/assignments/assignment-a/observations": `{"observations":[{"id":"observation:assignment-a:tetragon-host","type":"tetragon","status":"ready","correlation_id":"assignment-a:tetragon-host:sandbox-a","external_ref":"tetragon://sandbox/sandbox-a"}]}`,
		"/v1/sandboxes/sandbox-a":                         `{"id":"sandbox-a","generation":1}`,
		"/v1/admin/rooms/assignment-a":                    `{"topology":{"nodes":[{"id":"portal"}]}}`,
		"/v1/topologies/cf-sandbox-a-g1/nodes/portal":     `{"attributes":{"container_id":"abc123"}}`,
	})

	command := exec.Command("sh", "observation-e2e.sh")
	command.Dir = "."
	command.Env = append(os.Environ(),
		"PATH="+binDir+":"+os.Getenv("PATH"),
		"CYBERFIELD_COMPOSE_ENV_FILE="+envFile,
		"CYBERFIELD_OBSERVATION_WORK_DIR="+workDir,
		"CYBERFIELD_OBSERVATION_ASSIGNMENT_ID=assignment-a",
		"CYBERFIELD_OBSERVATION_EVENTS="+eventsFile,
	)
	output, err := command.CombinedOutput()
	require.NoError(t, err, string(output))
	require.Contains(t, string(output), "observation query matched events for assignment-a")

	matched, err := os.ReadFile(filepath.Join(workDir, "tetragon-matched.jsonl"))
	require.NoError(t, err)
	lines := strings.Split(strings.TrimSpace(string(matched)), "\n")
	require.Len(t, lines, 1)
	require.Contains(t, lines[0], `"node_id":"portal"`)
}

func installObservationGateFakeCurl(t *testing.T, dir string, responses map[string]string) {
	t.Helper()
	responsePath := filepath.Join(dir, "responses.json")
	file, err := os.Create(responsePath)
	require.NoError(t, err)
	require.NoError(t, json.NewEncoder(file).Encode(responses))
	require.NoError(t, file.Close())
	script := fmt.Sprintf(`#!/bin/sh
set -eu
url=
while [ "$#" -gt 0 ]; do
  case "$1" in
    http://*)
      url=$1
      shift ;;
    *)
      shift ;;
  esac
done
python3 - "$url" %q <<'PY'
import json
import sys
from urllib.parse import urlparse
url, response_path = sys.argv[1], sys.argv[2]
path = urlparse(url).path
with open(response_path, "r", encoding="utf-8") as stream:
    responses = json.load(stream)
if path not in responses:
    print("missing response for " + path, file=sys.stderr)
    raise SystemExit(22)
print(responses[path])
PY
`, responsePath)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "curl"), []byte(script), 0o700))
}

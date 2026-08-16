package singlehost_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMilestoneRetainsTwoDistinctReadySandboxesWithoutSecrets(t *testing.T) {
	runtimeRoot, tools := milestoneFixture(t)
	result := runScript(t, "milestone.sh", map[string]string{
		"PATH": tools + ":" + os.Getenv("PATH"), "CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot,
		"CYBERFIELD_SINGLE_HOST_CLI": filepath.Join(tools, "cyberfield"), "CYBERFIELD_SINGLE_HOST_POLL_INTERVAL": "0",
	})
	require.NoError(t, result.err, result.output)
	raw, err := os.ReadFile(filepath.Join(runtimeRoot, "milestone.json"))
	require.NoError(t, err)
	require.NotContains(t, string(raw), "secret_ref")
	require.NotContains(t, string(raw), "flag{")
	var state struct {
		RevisionID         string   `json:"revision_id"`
		SandboxIDs         []string `json:"sandbox_ids"`
		TopologyIdentities []string `json:"topology_identities"`
		Digests            []string `json:"digests"`
	}
	require.NoError(t, json.Unmarshal(raw, &state))
	require.Equal(t, "rev-a", state.RevisionID)
	require.Equal(t, []string{"box-a", "box-b"}, state.SandboxIDs)
	require.Equal(t, []string{"cf-box-a-g1", "cf-box-b-g1"}, state.TopologyIdentities)
	require.Len(t, state.Digests, 2)
	require.NotEqual(t, state.Digests[0], state.Digests[1])
}

func TestMilestoneRefusesToOverwriteAnotherRevision(t *testing.T) {
	runtimeRoot, tools := milestoneFixture(t)
	callLog := filepath.Join(runtimeRoot, "cli-calls.log")
	writeExecutable(t, filepath.Join(tools, "cyberfield"), `#!/bin/sh
printf '%s\n' "$*" >> "$CYBERFIELD_CLI_CALL_LOG"
case "$*" in
  *"scenario resolve"*) printf '%s\n' rev-a ;;
  *"scenario publish"*|*"scenario prepare"*) exit 9 ;;
  *) exit 2 ;;
esac
`)
	require.NoError(t, os.WriteFile(filepath.Join(runtimeRoot, "milestone.json"), []byte(`{"api_url":"http://cyberfield.test","created_at":"2026-01-01T00:00:00Z","digests":["a","b"],"revision_id":"rev-other","sandbox_ids":["box-a","box-b"],"topology_identities":["cf-box-a-g1","cf-box-b-g1"]}`), 0o600))
	result := runScript(t, "milestone.sh", map[string]string{
		"PATH": tools + ":" + os.Getenv("PATH"), "CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot,
		"CYBERFIELD_SINGLE_HOST_CLI": filepath.Join(tools, "cyberfield"), "CYBERFIELD_SINGLE_HOST_POLL_INTERVAL": "0",
		"CYBERFIELD_CLI_CALL_LOG": callLog,
	})
	require.Error(t, result.err)
	require.Contains(t, result.output, "belongs to revision rev-other")
	raw, err := os.ReadFile(filepath.Join(runtimeRoot, "milestone.json"))
	require.NoError(t, err)
	require.JSONEq(t, `{"api_url":"http://cyberfield.test","created_at":"2026-01-01T00:00:00Z","digests":["a","b"],"revision_id":"rev-other","sandbox_ids":["box-a","box-b"],"topology_identities":["cf-box-a-g1","cf-box-b-g1"]}`, string(raw))
	calls, err := os.ReadFile(callLog)
	require.NoError(t, err)
	require.Contains(t, string(calls), "scenario resolve")
	require.NotContains(t, string(calls), "scenario publish")
	require.NotContains(t, string(calls), "scenario prepare")
}

func TestMilestoneCanRecordTwoSpecifiedExistingSandboxes(t *testing.T) {
	runtimeRoot, tools := milestoneFixture(t)
	cli := `#!/bin/sh
case "$*" in
  *"scenario resolve"*) printf '%s\n' rev-a ;;
  *"scenario publish"*) printf '%s\n' rev-a ;;
  *"scenario prepare"*) exit 9 ;;
  *) exit 2 ;;
esac
`
	writeExecutable(t, filepath.Join(tools, "cyberfield"), cli)
	result := runScript(t, "milestone.sh", map[string]string{
		"PATH": tools + ":" + os.Getenv("PATH"), "CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot,
		"CYBERFIELD_SINGLE_HOST_CLI": filepath.Join(tools, "cyberfield"), "CYBERFIELD_SINGLE_HOST_POLL_INTERVAL": "0",
		"CYBERFIELD_SINGLE_HOST_RETAIN_SANDBOXES": "box-a box-b",
	})
	require.NoError(t, result.err, result.output)
	raw, err := os.ReadFile(filepath.Join(runtimeRoot, "milestone.json"))
	require.NoError(t, err)
	require.Contains(t, string(raw), `"box-a"`)
	require.Contains(t, string(raw), `"box-b"`)
}

func TestMilestoneRejectsIncompleteExistingStateForCurrentRevision(t *testing.T) {
	runtimeRoot, tools := milestoneFixture(t)
	require.NoError(t, os.WriteFile(filepath.Join(runtimeRoot, "milestone.json"), []byte(`{"revision_id":"rev-a"}`), 0o600))
	result := runScript(t, "milestone.sh", map[string]string{
		"PATH": tools + ":" + os.Getenv("PATH"), "CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot,
		"CYBERFIELD_SINGLE_HOST_CLI": filepath.Join(tools, "cyberfield"), "CYBERFIELD_SINGLE_HOST_POLL_INTERVAL": "0",
	})
	require.Error(t, result.err)
	require.Contains(t, result.output, "invalid existing milestone state")
}

func TestMilestoneRequiresHealthySysboxTopologies(t *testing.T) {
	runtimeRoot, tools := milestoneFixture(t)
	curl := `#!/bin/sh
case "$*" in
  *"/health") printf '%s' '{"status":"drifted"}' ;;
  *box-a) printf '%s' '{"id":"box-a","revision_id":"rev-a","generation":1,"state":"ready","initialization":{"generated_values":[{"purpose":"canary","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}]}}' ;;
  *box-b) printf '%s' '{"id":"box-b","revision_id":"rev-a","generation":1,"state":"ready","initialization":{"generated_values":[{"purpose":"canary","digest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}]}}' ;;
  *) exit 22 ;;
esac
`
	writeExecutable(t, filepath.Join(tools, "curl"), curl)
	result := runScript(t, "milestone.sh", map[string]string{
		"PATH": tools + ":" + os.Getenv("PATH"), "CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot,
		"CYBERFIELD_SINGLE_HOST_CLI": filepath.Join(tools, "cyberfield"), "CYBERFIELD_SINGLE_HOST_POLL_INTERVAL": "0",
	})
	require.Error(t, result.err)
	require.Contains(t, result.output, "topology is not healthy")
}

func TestMilestoneRejectsRuntimeCredentialsInLogs(t *testing.T) {
	runtimeRoot, tools := milestoneFixture(t)
	require.NoError(t, os.MkdirAll(filepath.Join(runtimeRoot, "logs"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(runtimeRoot, "logs", "service.log"), []byte("leaked master-key-test"), 0o600))
	result := runScript(t, "milestone.sh", map[string]string{
		"PATH": tools + ":" + os.Getenv("PATH"), "CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot,
		"CYBERFIELD_SINGLE_HOST_CLI": filepath.Join(tools, "cyberfield"), "CYBERFIELD_SINGLE_HOST_POLL_INTERVAL": "0",
	})
	require.Error(t, result.err)
	require.Contains(t, result.output, "runtime credential")
}

func TestMilestoneDoesNotPutCredentialsInCurlArguments(t *testing.T) {
	runtimeRoot, tools := milestoneFixture(t)
	logPath := filepath.Join(t.TempDir(), "curl-args.log")
	result := runScript(t, "milestone.sh", map[string]string{
		"PATH": tools + ":" + os.Getenv("PATH"), "CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot,
		"CYBERFIELD_SINGLE_HOST_CLI": filepath.Join(tools, "cyberfield"), "CYBERFIELD_SINGLE_HOST_POLL_INTERVAL": "0",
		"CURL_ARGUMENT_LOG": logPath,
	})
	require.NoError(t, result.err, result.output)
	raw, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "sysbox-token-test")
	require.NotContains(t, string(raw), "master-key-test")
}

func milestoneFixture(t *testing.T) (string, string) {
	t.Helper()
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	require.NoError(t, os.MkdirAll(runtimeRoot, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(runtimeRoot, "cyberfield.env"), []byte("CYBERFIELD_API_URL='http://cyberfield.test'\nCYBERFIELD_SYSBOX_URL='http://sysbox.test'\nCYBERFIELD_SYSBOX_TOKEN='sysbox-token-test'\nCYBERFIELD_SECRET_MASTER_KEY='master-key-test'\n"), 0o600))
	tools := fakeTools(t)
	cli := `#!/bin/sh
case "$*" in
  *"scenario resolve"*) printf '%s\n' rev-a ;;
  *"scenario publish"*) printf '%s\n' rev-a ;;
  *"scenario prepare"*) printf '%s\n' box-a box-b ;;
  *) exit 2 ;;
esac
`
	writeExecutable(t, filepath.Join(tools, "cyberfield"), cli)
	curl := `#!/bin/sh
[ -z "${CURL_ARGUMENT_LOG:-}" ] || printf '%s\n' "$*" >>"$CURL_ARGUMENT_LOG"
case "$*" in
	*"/health") printf '%s' '{"status":"healthy"}' ;;
	*box-a) printf '%s' '{"id":"box-a","revision_id":"rev-a","generation":1,"state":"ready","initialization":{"generated_values":[{"purpose":"canary","digest":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}]}}' ;;
  *box-b) printf '%s' '{"id":"box-b","revision_id":"rev-a","generation":1,"state":"ready","initialization":{"generated_values":[{"purpose":"canary","digest":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}]}}' ;;
  *) exit 22 ;;
esac
`
	writeExecutable(t, filepath.Join(tools, "curl"), curl)
	return runtimeRoot, tools
}

func assertNoSensitiveMilestoneKeys(t *testing.T, raw []byte) {
	t.Helper()
	for _, forbidden := range []string{"secret", "plaintext", "token", "value"} {
		require.NotContains(t, strings.ToLower(string(raw)), forbidden)
	}
}

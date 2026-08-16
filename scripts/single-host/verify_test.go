package singlehost_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const (
	postgresGate = "TestInitializationRecoversThroughPostgresAndRiverWithoutPlaintextLeaks"
	sysboxGate   = "TestPrivilegedSandboxInitialization"
)

func TestVerifyRejectsSkippedRequiredGate(t *testing.T) {
	result, _ := runVerifier(t, map[string]string{
		postgresGate: testEvent("skip", postgresGate),
		sysboxGate:   testEvent("pass", sysboxGate),
	})

	require.Error(t, result.err)
	require.Contains(t, result.output, postgresGate+" was skipped")
}

func TestVerifyRejectsMissingRequiredTestPass(t *testing.T) {
	result, _ := runVerifier(t, map[string]string{
		postgresGate: `{"Action":"pass","Package":"example/integration"}`,
		sysboxGate:   testEvent("pass", sysboxGate),
	})

	require.Error(t, result.err)
	require.Contains(t, result.output, postgresGate+" did not emit a PASS event")
}

func TestVerifyRejectsFailedRequiredGate(t *testing.T) {
	result, _ := runVerifier(t, map[string]string{
		postgresGate: testEvent("pass", postgresGate),
		sysboxGate:   testEvent("fail", sysboxGate),
	})

	require.Error(t, result.err)
	require.Contains(t, result.output, sysboxGate+" failed")
}

func TestVerifyRunsExactGatesAndPreservesLogs(t *testing.T) {
	result, runtimeRoot := runVerifier(t, map[string]string{
		postgresGate: testEvent("pass", postgresGate),
		sysboxGate:   testEvent("pass", sysboxGate),
	})

	require.NoError(t, result.err, result.output)
	invocations, err := os.ReadFile(filepath.Join(runtimeRoot, "go-invocations"))
	require.NoError(t, err)
	commands := string(invocations)
	require.Contains(t, commands, "-json ./tests/integration -run ^"+postgresGate+"$ -count=1")
	require.Contains(t, commands, "-json ./tests/e2e -run ^"+sysboxGate+"$ -count=1")
	require.Equal(t, 2, strings.Count(commands, "-count=1"))
	require.Contains(t, commands, "db=postgres://test/cyberfield e2e=1")

	for _, name := range []string{"postgres-river.json", "sysbox-ansible.json"} {
		raw, readErr := os.ReadFile(filepath.Join(runtimeRoot, "logs", name))
		require.NoError(t, readErr)
		require.Contains(t, string(raw), `"Action":"pass"`)
	}
}

func runVerifier(t *testing.T, events map[string]string) (scriptResult, string) {
	t.Helper()
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	require.NoError(t, os.MkdirAll(runtimeRoot, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(runtimeRoot, "cyberfield.env"), []byte("export CYBERFIELD_TEST_DATABASE_URL='postgres://test/cyberfield'\nexport CYBERFIELD_INITIALIZATION_E2E='1'\n"), 0o600))
	tools := fakeTools(t)
	goScript := `#!/bin/sh
printf '%s\n' "$*" >>"$CYBERFIELD_VERIFY_INVOCATIONS"
printf 'db=%s e2e=%s\n' "${CYBERFIELD_TEST_DATABASE_URL:-}" "${CYBERFIELD_INITIALIZATION_E2E:-}" >>"$CYBERFIELD_VERIFY_INVOCATIONS"
case "$*" in
  *TestInitializationRecoversThroughPostgresAndRiverWithoutPlaintextLeaks*) printf '%s\n' "$CYBERFIELD_VERIFY_POSTGRES_EVENT" ;;
  *TestPrivilegedSandboxInitialization*) printf '%s\n' "$CYBERFIELD_VERIFY_SYSBOX_EVENT" ;;
  *) exit 64 ;;
esac
`
	writeExecutable(t, filepath.Join(tools, "go"), goScript)
	result := runScript(t, "verify.sh", map[string]string{
		"PATH":                             tools + ":" + os.Getenv("PATH"),
		"CYBERFIELD_SINGLE_HOST_RUNTIME":   runtimeRoot,
		"CYBERFIELD_VERIFY_INVOCATIONS":    filepath.Join(runtimeRoot, "go-invocations"),
		"CYBERFIELD_VERIFY_POSTGRES_EVENT": events[postgresGate],
		"CYBERFIELD_VERIFY_SYSBOX_EVENT":   events[sysboxGate],
	})
	return result, runtimeRoot
}

func testEvent(action, test string) string {
	return `{"Action":"` + action + `","Package":"example","Test":"` + test + `"}`
}

package compose

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSysboxRegisterRetainsMatchingIdentity(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, "identity.json")
	require.NoError(t, os.WriteFile(identity, []byte(`{"id":"pilot-agent","capabilities":["docker","network","tap","veth"]}`), 0o600))
	logPath := filepath.Join(dir, "sysbox.log")
	installFakeSysbox(t, dir, logPath)

	output, err := runSysboxRegister(t, dir, identity, "docker,network,tap,veth")
	require.NoError(t, err, string(output))
	require.Contains(t, string(output), "existing private identity retained")
	_, err = os.Stat(logPath)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestSysboxRegisterAtomicallyRefreshesChangedCapabilities(t *testing.T) {
	dir := t.TempDir()
	identity := filepath.Join(dir, "identity.json")
	require.NoError(t, os.WriteFile(identity, []byte(`{"id":"pilot-agent","capabilities":["docker","network","veth"]}`), 0o600))
	logPath := filepath.Join(dir, "sysbox.log")
	installFakeSysbox(t, dir, logPath)

	output, err := runSysboxRegister(t, dir, identity, "docker,network,tap,veth")
	require.NoError(t, err, string(output))
	require.Contains(t, string(output), "identity capabilities refreshed")
	raw, err := os.ReadFile(identity)
	require.NoError(t, err)
	require.JSONEq(t, `{"id":"pilot-agent","capabilities":["docker","network","tap","veth"]}`, string(raw))
	info, err := os.Stat(identity)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func runSysboxRegister(t *testing.T, dir, identity, capabilities string) ([]byte, error) {
	t.Helper()
	cmd := exec.Command("sh", "sysbox-register.sh")
	cmd.Env = append(os.Environ(),
		"PATH="+dir+":"+os.Getenv("PATH"),
		"CYBERFIELD_SYSBOX_IDENTITY_FILE="+identity,
		"CYBERFIELD_SYSBOX_URL=http://sysbox.test",
		"SYSBOX_API_TOKEN=test-token",
		"CYBERFIELD_SYSBOX_AGENT_ID=pilot-agent",
		"CYBERFIELD_SYSBOX_AGENT_NAME=Pilot Agent",
		"CYBERFIELD_SYSBOX_REQUIRED_CAPABILITIES="+capabilities,
	)
	return cmd.CombinedOutput()
}

func installFakeSysbox(t *testing.T, dir, logPath string) {
	t.Helper()
	script := `#!/bin/sh
set -eu
printf '%s\n' "$*" >"` + logPath + `"
capabilities=
identity=
while [ "$#" -gt 0 ]; do
  case "$1" in
    --capabilities) capabilities=$2; shift 2 ;;
    --identity) identity=$2; shift 2 ;;
    *) shift ;;
  esac
done
python3 - "$identity" "$capabilities" <<'PY'
import json, sys
with open(sys.argv[1], 'w', encoding='utf-8') as stream:
    json.dump({'id': 'pilot-agent', 'capabilities': sys.argv[2].split(',')}, stream)
PY
`
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sysbox"), []byte(script), 0o755))
}

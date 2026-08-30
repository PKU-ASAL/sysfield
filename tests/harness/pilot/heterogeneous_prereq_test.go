package pilot_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHeterogeneousPrerequisiteRejectsDeclaredButUnavailableCapability(t *testing.T) {
	tools, env := heterogeneousFixture(t)
	writePilotExecutable(t, filepath.Join(tools, "curl"), `#!/bin/sh
case "$*" in
  *inventory*) printf '%s' '{"agent_id":"host-a","status":"fresh","capabilities":["docker","network","veth","firecracker","kvm","libvirt","guest-exec"]}' ;;
  *) printf '%s' '{"id":"host-a","status":"online","capabilities":["docker","network","veth","firecracker","kvm","libvirt","guest-exec"]}' ;;
esac
`)

	result := runPilotScript(t, env, "heterogeneous-prereq.sh")
	require.Error(t, result.err)
	require.Contains(t, result.output, "guest-files")
}

func TestHeterogeneousPrerequisiteAcceptsRealAgentAndHostEvidence(t *testing.T) {
	tools, env := heterogeneousFixture(t)
	writePilotExecutable(t, filepath.Join(tools, "curl"), `#!/bin/sh
case "$*" in
  *inventory*) printf '%s' '{"agent_id":"host-a","status":"fresh","stale":false,"capabilities":["docker","network","tap","veth","firecracker","kvm","libvirt","guest-exec","guest-files"]}' ;;
  *) printf '%s' '{"id":"host-a","status":"online","capabilities":["docker","network","tap","veth","firecracker","kvm","libvirt","guest-exec","guest-files"]}' ;;
esac
`)

	result := runPilotScript(t, env, "heterogeneous-prereq.sh")
	require.NoError(t, result.err, result.output)
	require.Contains(t, result.output, "heterogeneous prerequisites: ready")
}

func heterogeneousFixture(t *testing.T) (string, map[string]string) {
	t.Helper()
	root := t.TempDir()
	tools := filepath.Join(root, "bin")
	require.NoError(t, os.MkdirAll(tools, 0o700))
	for _, name := range []string{"firecracker", "virsh", "qemu-img", "genisoimage"} {
		writePilotExecutable(t, filepath.Join(tools, name), "#!/bin/sh\nexit 0\n")
	}
	assets := map[string]string{}
	for _, name := range []string{"kvm", "kernel", "rootfs", "qcow2"} {
		path := filepath.Join(root, name)
		require.NoError(t, os.WriteFile(path, []byte(name), 0o600))
		assets[name] = path
	}
	return tools, map[string]string{
		"PATH":                                tools + ":" + os.Getenv("PATH"),
		"CYBERFIELD_SYSBOX_URL":               "http://sysbox.test",
		"CYBERFIELD_SYSBOX_TOKEN":             "test-token",
		"CYBERFIELD_SYSBOX_AGENT_ID":          "host-a",
		"CYBERFIELD_PILOT_KVM_DEVICE":         assets["kvm"],
		"CYBERFIELD_PILOT_FIRECRACKER_BINARY": filepath.Join(tools, "firecracker"),
		"CYBERFIELD_PILOT_FIRECRACKER_KERNEL": assets["kernel"],
		"CYBERFIELD_PILOT_FIRECRACKER_ROOTFS": assets["rootfs"],
		"CYBERFIELD_PILOT_LIBVIRT_IMAGE":      assets["qcow2"],
	}
}

func runPilotScript(t *testing.T, env map[string]string, name string) struct {
	output string
	err    error
} {
	t.Helper()
	command := exec.Command("sh", name)
	command.Dir = "."
	command.Env = os.Environ()
	for key, value := range env {
		command.Env = append(command.Env, key+"="+value)
	}
	raw, err := command.CombinedOutput()
	return struct {
		output string
		err    error
	}{string(raw), err}
}

func writePilotExecutable(t *testing.T, path, content string) {
	t.Helper()
	require.False(t, strings.ContainsRune(path, '\x00'))
	require.NoError(t, os.WriteFile(path, []byte(content), 0o700))
}

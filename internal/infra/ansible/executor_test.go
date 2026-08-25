package ansible

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/stretchr/testify/require"
)

func TestNewHostExecutorChecksAnsibleCoreVersion(t *testing.T) {
	root := t.TempDir()
	binary := writeFakeAnsible(t, root, `
if [ "$1" = "--version" ]; then
	  printf 'ansible-playbook [core 2.21.2]\n'
  exit 0
fi
`)
	_, err := NewHostExecutor(Config{Binary: binary, PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "api-token"})
	require.NoError(t, err)

	for _, version := range []string{"2.20.9", "2.22.0", "3.21.0"} {
		t.Run(version, func(t *testing.T) {
			bad := writeExecutable(t, filepath.Join(root, "bad-ansible-"+version), "#!/bin/sh\nprintf 'ansible-playbook [core "+version+"]\\n'\n")
			_, loadErr := NewHostExecutor(Config{Binary: bad, PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "api-token"})
			require.ErrorContains(t, loadErr, "unsupported ansible-core")
		})
	}
}

func TestNewHostExecutorPinsVersionCheckLocalTempToWorkRoot(t *testing.T) {
	root := t.TempDir()
	binary := writeExecutable(t, filepath.Join(root, "ansible-with-local-temp-check"), `#!/bin/sh
case "$ANSIBLE_CONFIG" in *.cfg) ;; *) exit 8 ;; esac
if [ "$1" = "--version" ] && [ "$ANSIBLE_LOCAL_TEMP" = "`+root+`" ] && [ -f "$ANSIBLE_CONFIG" ]; then
  printf 'ansible-playbook [core 2.21.2]\n'
  exit 0
fi
exit 9
`)
	_, err := NewHostExecutor(Config{Binary: binary, PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "api-token"})
	require.NoError(t, err)
}

func TestNewHostExecutorRejectsUntrustedDeploymentPaths(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Chmod(root, 0o700))
	binary := writeFakeAnsible(t, root, "exit 0")
	plugin := makePluginDir(t, root)

	pluginLink := filepath.Join(root, "plugin-link")
	require.NoError(t, os.Symlink(plugin, pluginLink))
	_, err := NewHostExecutor(Config{Binary: binary, PluginPath: pluginLink, WorkRoot: root, SysboxToken: "token"})
	require.ErrorContains(t, err, "symbolic link")

	work := filepath.Join(root, "work")
	require.NoError(t, os.Mkdir(work, 0o700))
	workLink := filepath.Join(root, "work-link")
	require.NoError(t, os.Symlink(work, workLink))
	_, err = NewHostExecutor(Config{Binary: binary, PluginPath: plugin, WorkRoot: workLink, SysboxToken: "token"})
	require.ErrorContains(t, err, "symbolic link")

	require.NoError(t, os.Chmod(plugin, 0o722))
	_, err = NewHostExecutor(Config{Binary: binary, PluginPath: plugin, WorkRoot: work, SysboxToken: "token"})
	require.ErrorContains(t, err, "writable")
	require.NoError(t, os.Chmod(plugin, 0o700))
	require.NoError(t, os.Chmod(binary, 0o722))
	_, err = NewHostExecutor(Config{Binary: binary, PluginPath: plugin, WorkRoot: work, SysboxToken: "token"})
	require.ErrorContains(t, err, "writable")
	require.NoError(t, os.Chmod(binary, 0o700))
	require.NoError(t, os.Chmod(work, 0o755))
	_, err = NewHostExecutor(Config{Binary: binary, PluginPath: plugin, WorkRoot: work, SysboxToken: "token"})
	require.ErrorContains(t, err, "0700")
}

func TestNewHostExecutorRejectsWritableNonStickyAncestor(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Chmod(root, 0o777))
	plugin := filepath.Join(root, "trusted", "plugins")
	require.NoError(t, os.MkdirAll(plugin, 0o700))
	work := filepath.Join(root, "trusted", "work")
	require.NoError(t, os.Mkdir(work, 0o700))
	binary := writeFakeAnsible(t, filepath.Join(root, "trusted"), "exit 0")
	_, err := NewHostExecutor(Config{Binary: binary, PluginPath: plugin, WorkRoot: work, SysboxToken: "token"})
	require.ErrorContains(t, err, "ancestor")
}

func TestNewHostExecutorCanonicalizesTrustedPathsAndCreatesPrivateWorkRoot(t *testing.T) {
	root := t.TempDir()
	require.NoError(t, os.Chmod(root, 0o700))
	binary := writeFakeAnsible(t, root, "exit 0")
	binaryLink := filepath.Join(root, "ansible-playbook-link")
	require.NoError(t, os.Symlink(binary, binaryLink))
	plugin := makePluginDir(t, root)
	work := filepath.Join(root, "new-parent", "new-work")
	executor, err := NewHostExecutor(Config{Binary: binaryLink, PluginPath: plugin, WorkRoot: work, SysboxToken: "token"})
	require.NoError(t, err)
	require.Equal(t, binary, executor.binary)
	require.Equal(t, plugin, executor.pluginPath)
	require.Equal(t, work, executor.workRoot)
	info, err := os.Stat(work)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o700), info.Mode().Perm())
}

func TestNewHostExecutorVersionCheckKillsForkedChildren(t *testing.T) {
	root := t.TempDir()
	binary := writeExecutable(t, filepath.Join(root, "forking-version"), `#!/bin/sh
if [ "$1" = "--version" ]; then
  sleep 30 &
  printf 'ansible-playbook [core 2.21.2]\n'
  exit 0
fi
`)
	started := time.Now()
	_, err := NewHostExecutor(Config{Binary: binary, PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "token"})
	require.Error(t, err)
	require.Less(t, time.Since(started), 7*time.Second)
}

func TestHostExecutorCreatesIsolatedDeterministicRunAndCleansIt(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "bundle")
	require.NoError(t, os.Mkdir(bundle, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(bundle, "playbook.yaml"), []byte("- hosts: all\n"), 0o600))
	record := filepath.Join(root, "record.json")
	binary := writeFakeAnsible(t, root, `
python3 - "`+record+`" "$@" <<'PY'
import json, os, stat, sys
record, *argv = sys.argv[1:]
inventory = argv[argv.index('-i') + 1]
vars_arg = argv[argv.index('--extra-vars') + 1]
vars_path = vars_arg[1:]
with open(inventory, encoding='utf-8') as f: inv = json.load(f)
with open(vars_path, encoding='utf-8') as f: values = json.load(f)
with open(os.environ['ANSIBLE_CONFIG'], encoding='utf-8') as f: cfg = f.read()
payload = {
  'argv': argv, 'env': dict(os.environ), 'inventory': inv, 'values': values,
  'config': cfg, 'work_mode': stat.S_IMODE(os.stat(os.path.dirname(inventory)).st_mode),
  'inventory_mode': stat.S_IMODE(os.stat(inventory).st_mode),
  'vars_mode': stat.S_IMODE(os.stat(vars_path).st_mode),
}
with open(record, 'w', encoding='utf-8') as f: json.dump(payload, f)
PY
`)
	executor, err := NewHostExecutor(Config{
		Binary: binary, PluginPath: makePluginDir(t, root), WorkRoot: root,
		SysboxToken: "api-token",
	})
	require.NoError(t, err)
	result, err := executor.Run(context.Background(), initialization.AnsibleRunRequest{
		BundleDir: bundle, Playbook: "playbook.yaml", SysboxURL: "https://sysbox.test",
		Topology: "sandbox-001", Nodes: []string{"web", "db"},
		Values: map[string][]byte{"web_proof": []byte("flag{secret-value}")}, Timeout: 5 * time.Second,
	})
	require.NoError(t, err)
	require.Equal(t, 0, result.ExitCode)

	var got runRecord
	raw, err := os.ReadFile(record)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(raw, &got))
	require.Equal(t, 0o700, got.WorkMode)
	require.Equal(t, 0o600, got.InventoryMode)
	require.Equal(t, 0o600, got.VarsMode)
	require.Equal(t, map[string]any{"cyberfield_values": map[string]any{"web_proof": "flag{secret-value}"}}, got.Values)
	require.Equal(t, map[string]any{"all": map[string]any{"hosts": map[string]any{
		"db":  map[string]any{"ansible_command_timeout": float64(5), "ansible_connection": "cyberfield_sysbox", "ansible_remote_tmp": "/tmp/.cyberfield-ansible", "cyberfield_node": "db", "cyberfield_sysbox_url": "https://sysbox.test", "cyberfield_topology": "sandbox-001"},
		"web": map[string]any{"ansible_command_timeout": float64(5), "ansible_connection": "cyberfield_sysbox", "ansible_remote_tmp": "/tmp/.cyberfield-ansible", "cyberfield_node": "web", "cyberfield_sysbox_url": "https://sysbox.test", "cyberfield_topology": "sandbox-001"},
	}}}, got.Inventory)
	require.Contains(t, got.Config, "host_key_checking = False")
	require.Equal(t, "api-token", got.Env["CYBERFIELD_SYSBOX_TOKEN"])
	require.Equal(t, executor.pluginPath, got.Env["ANSIBLE_CONNECTION_PLUGINS"])
	require.Equal(t, executor.workRoot, got.Env["ANSIBLE_LOCAL_TEMP"])
	require.NotEmpty(t, got.Env["ANSIBLE_CONFIG"])
	require.NotContains(t, strings.Join(got.Argv, " "), "secret-value")
	require.NotContains(t, strings.Join(envPairs(got.Env), " "), "secret-value")
	require.Equal(t, []string{"-i", got.Argv[1], "--extra-vars", got.Argv[3], got.Argv[4]}, got.Argv)
	require.Contains(t, got.Argv[4], workPrefix)
	require.NotEqual(t, filepath.Join(bundle, "playbook.yaml"), got.Argv[4])
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	for _, entry := range entries {
		require.False(t, strings.HasPrefix(entry.Name(), workPrefix), "stale execution directory: %s", entry.Name())
	}
}

func TestHostExecutorBoundsAndRedactsDiagnosticsOnNonZeroExit(t *testing.T) {
	root, bundle := executorFixture(t)
	binary := writeFakeAnsible(t, root, `
printf 'stdout flag{one} %05000d\n' 0
printf 'stderr flag{two} api-token\n' >&2
exit 7
`)
	executor, err := NewHostExecutor(Config{Binary: binary, PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "api-token", MaxOutputBytes: 1024})
	require.NoError(t, err)
	result, err := executor.Run(context.Background(), initialization.AnsibleRunRequest{BundleDir: bundle, Playbook: "playbook.yaml", SysboxURL: "http://sysbox", Topology: "box", Nodes: []string{"web"}, Values: map[string][]byte{"one": []byte("flag{one}"), "two": []byte("flag{two}")}, Timeout: time.Second})
	require.NoError(t, err)
	require.Equal(t, 7, result.ExitCode)
	require.LessOrEqual(t, len(result.Diagnostics), 1024)
	require.NotContains(t, result.Diagnostics, "flag{one}")
	require.NotContains(t, result.Diagnostics, "flag{two}")
	require.NotContains(t, result.Diagnostics, "api-token")
	require.Contains(t, result.Diagnostics, "[REDACTED]")
	assertNoWorkDirs(t, root)
}

func TestHostExecutorRedactsLongSecretAcrossOutputBoundary(t *testing.T) {
	root, bundle := executorFixture(t)
	longSecret := strings.Repeat("sensitive-", 100)
	binary := writeFakeAnsible(t, root, "printf '%s' \"$CYBERFIELD_TEST_LONG_OUTPUT\"; exit 7")
	// The fake receives the value as test fixture input; production generated values
	// remain exclusively in vars.json.
	t.Setenv("CYBERFIELD_TEST_UNUSED", longSecret)
	executor, err := NewHostExecutor(Config{Binary: binary, PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "api-token", MaxOutputBytes: 1024})
	require.NoError(t, err)
	// Make the playbook process emit the value by embedding it in its fixture script.
	require.NoError(t, os.WriteFile(binary, []byte("#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then printf 'ansible-playbook [core 2.21.2]\\n'; exit 0; fi\nprintf '%s' '"+longSecret+"'\nexit 7\n"), 0o700))
	result, err := executor.Run(context.Background(), initialization.AnsibleRunRequest{BundleDir: bundle, Playbook: "playbook.yaml", SysboxURL: "http://sysbox", Topology: "box", Nodes: []string{"web"}, Values: map[string][]byte{"long": []byte(longSecret)}, Timeout: time.Second})
	require.NoError(t, err)
	require.NotContains(t, result.Diagnostics, "sensitive-")
	require.Contains(t, result.Diagnostics, "[REDACTED]")
}

func TestDiagnosticLookaheadAtMaximumBudgetDoesNotLeakSecretPrefix(t *testing.T) {
	const budget = 16 << 20
	secret := strings.Repeat("secret-prefix-", 200)
	buffer, err := newDiagnosticBuffer(budget, []string{secret})
	require.NoError(t, err)
	_, err = buffer.Write([]byte(strings.Repeat("x", budget-100)))
	require.NoError(t, err)
	_, err = buffer.Write([]byte(secret))
	require.NoError(t, err)
	got := buffer.Sanitized([]string{secret}, budget)
	require.Len(t, got, budget-100+len("[REDACTED]"))
	require.NotContains(t, got, "secret-prefix-")
}

func TestHostExecutorRejectsOversizedSecrets(t *testing.T) {
	root, bundle := executorFixture(t)
	binary := writeFakeAnsible(t, root, "exit 0")
	_, err := NewHostExecutor(Config{Binary: binary, PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: strings.Repeat("t", 8193)})
	require.ErrorContains(t, err, "token")
	executor, err := NewHostExecutor(Config{Binary: binary, PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "token"})
	require.NoError(t, err)
	_, err = executor.Run(context.Background(), initialization.AnsibleRunRequest{BundleDir: bundle, Playbook: "playbook.yaml", SysboxURL: "http://sysbox", Topology: "box", Nodes: []string{"web"}, Values: map[string][]byte{"value": []byte(strings.Repeat("v", 4097))}, Timeout: time.Second})
	require.ErrorContains(t, err, "generated value")
}

func TestSnapshotBundleCountsDirectoriesTowardEntryLimit(t *testing.T) {
	source := t.TempDir()
	for i := 0; i <= maxBundleEntries; i++ {
		require.NoError(t, os.Mkdir(filepath.Join(source, fmt.Sprintf("dir-%04d", i)), 0o700))
	}
	err := snapshotBundle(source, filepath.Join(t.TempDir(), "snapshot"))
	require.ErrorContains(t, err, "entry limit")
}

func TestHostExecutorCancelsOnContextAndCleansUp(t *testing.T) {
	root, bundle := executorFixture(t)
	binary := writeFakeAnsible(t, root, `
trap 'exit 0' TERM
sleep 30
`)
	executor, err := NewHostExecutor(Config{Binary: binary, PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "api-token"})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	result, err := executor.Run(ctx, initialization.AnsibleRunRequest{BundleDir: bundle, Playbook: "playbook.yaml", SysboxURL: "http://sysbox", Topology: "box", Nodes: []string{"web"}, Timeout: 5 * time.Second})
	require.Error(t, err)
	require.True(t, errors.Is(err, context.DeadlineExceeded), "%v", err)
	require.Equal(t, -1, result.ExitCode)
	require.Positive(t, result.Duration)
	assertNoWorkDirs(t, root)
}

func TestHostExecutorUsesRequestTimeoutAndRejectsUnsafeInputs(t *testing.T) {
	root, bundle := executorFixture(t)
	binary := writeFakeAnsible(t, root, "sleep 30")
	executor, err := NewHostExecutor(Config{Binary: binary, PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "api-token", MaxTimeout: 120 * time.Millisecond})
	require.NoError(t, err)
	started := time.Now()
	_, err = executor.Run(context.Background(), initialization.AnsibleRunRequest{BundleDir: bundle, Playbook: "playbook.yaml", SysboxURL: "http://sysbox", Topology: "box", Nodes: []string{"web"}, Timeout: time.Second})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, time.Since(started), 2*time.Second)
	assertNoWorkDirs(t, root)

	_, err = executor.Run(context.Background(), initialization.AnsibleRunRequest{BundleDir: bundle, Playbook: "../outside.yaml", SysboxURL: "http://sysbox", Topology: "box", Nodes: []string{"web"}, Timeout: time.Second})
	require.ErrorContains(t, err, "playbook")
}

func TestNewHostExecutorRemovesStaleOwnedDirectories(t *testing.T) {
	root := t.TempDir()
	stale := filepath.Join(root, workPrefix+"stale")
	require.NoError(t, os.Mkdir(stale, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(stale, "vars.json"), []byte("old-secret"), 0o600))
	old := time.Now().Add(-25 * time.Hour)
	require.NoError(t, os.Chtimes(stale, old, old))
	recent := filepath.Join(root, workPrefix+"recent")
	require.NoError(t, os.Mkdir(recent, 0o700))
	target := filepath.Join(root, "symlink-target")
	require.NoError(t, os.Mkdir(target, 0o700))
	staleLink := filepath.Join(root, workPrefix+"old-link")
	require.NoError(t, os.Symlink(target, staleLink))
	require.NoError(t, os.Chtimes(staleLink, old, old))
	keep := filepath.Join(root, "unrelated")
	require.NoError(t, os.Mkdir(keep, 0o700))
	_, err := NewHostExecutor(Config{Binary: writeFakeAnsible(t, root, "exit 0"), PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "api-token"})
	require.NoError(t, err)
	_, err = os.Stat(stale)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(keep)
	require.NoError(t, err)
	_, err = os.Stat(recent)
	require.NoError(t, err)
	_, err = os.Lstat(staleLink)
	require.ErrorIs(t, err, os.ErrNotExist)
	_, err = os.Stat(target)
	require.NoError(t, err)
}

func TestStaleCleanupWindowIncludesMaximumRunAndGrace(t *testing.T) {
	root := t.TempDir()
	retain := filepath.Join(root, workPrefix+"within-window")
	remove := filepath.Join(root, workPrefix+"beyond-window")
	require.NoError(t, os.Mkdir(retain, 0o700))
	require.NoError(t, os.Mkdir(remove, 0o700))
	now := time.Now()
	require.NoError(t, os.Chtimes(retain, now.Add(-34*time.Minute), now.Add(-34*time.Minute)))
	require.NoError(t, os.Chtimes(remove, now.Add(-36*time.Minute), now.Add(-36*time.Minute)))
	_, err := NewHostExecutor(Config{Binary: writeFakeAnsible(t, root, "exit 0"), PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "token", MaxTimeout: 30 * time.Minute})
	require.NoError(t, err)
	_, err = os.Stat(retain)
	require.NoError(t, err)
	_, err = os.Stat(remove)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestHostExecutorSnapshotsEntireBundleBeforeExecution(t *testing.T) {
	root, bundle := executorFixture(t)
	require.NoError(t, os.MkdirAll(filepath.Join(bundle, "roles", "proof", "files"), 0o700))
	source := filepath.Join(bundle, "roles", "proof", "files", "payload")
	require.NoError(t, os.WriteFile(source, []byte("snapshot-content"), 0o600))
	record := filepath.Join(root, "snapshot-record")
	binary := writeFakeAnsible(t, root, `
printf 'mutated-source' > '`+source+`'
cat "$(dirname "$5")/roles/proof/files/payload" > '`+record+`'
`)
	executor, err := NewHostExecutor(Config{Binary: binary, PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "token"})
	require.NoError(t, err)
	_, err = executor.Run(context.Background(), initialization.AnsibleRunRequest{BundleDir: bundle, Playbook: "playbook.yaml", SysboxURL: "http://sysbox", Topology: "box", Nodes: []string{"web"}, Timeout: time.Second})
	require.NoError(t, err)
	raw, err := os.ReadFile(record)
	require.NoError(t, err)
	require.Equal(t, "snapshot-content", string(raw))
}

func TestHostExecutorRejectsUnsafeBundleEntries(t *testing.T) {
	for _, tc := range []struct {
		name   string
		create func(string) error
	}{
		{name: "symlink", create: func(bundle string) error {
			return os.Symlink(filepath.Join(bundle, "playbook.yaml"), filepath.Join(bundle, "unsafe"))
		}},
		{name: "fifo", create: func(bundle string) error { return syscall.Mkfifo(filepath.Join(bundle, "unsafe"), 0o600) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, bundle := executorFixture(t)
			require.NoError(t, tc.create(bundle))
			executor, err := NewHostExecutor(Config{Binary: writeFakeAnsible(t, root, "exit 0"), PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "token"})
			require.NoError(t, err)
			_, err = executor.Run(context.Background(), initialization.AnsibleRunRequest{BundleDir: bundle, Playbook: "playbook.yaml", SysboxURL: "http://sysbox", Topology: "box", Nodes: []string{"web"}, Timeout: time.Second})
			require.ErrorContains(t, err, "Bundle entry")
			assertNoWorkDirs(t, root)
		})
	}
}

func TestHostExecutorRequiresRegularSnapshotPlaybook(t *testing.T) {
	root, bundle := executorFixture(t)
	executor, err := NewHostExecutor(Config{Binary: writeFakeAnsible(t, root, "exit 0"), PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "token"})
	require.NoError(t, err)
	_, err = executor.Run(context.Background(), initialization.AnsibleRunRequest{BundleDir: bundle, Playbook: "missing.yaml", SysboxURL: "http://sysbox", Topology: "box", Nodes: []string{"web"}, Timeout: time.Second})
	require.ErrorContains(t, err, "playbook")
}

func TestHostExecutorCleansUpWhenProcessCannotStart(t *testing.T) {
	root, bundle := executorFixture(t)
	binary := writeFakeAnsible(t, root, "exit 0")
	executor, err := NewHostExecutor(Config{Binary: binary, PluginPath: makePluginDir(t, root), WorkRoot: root, SysboxToken: "api-token"})
	require.NoError(t, err)
	require.NoError(t, os.Remove(binary))
	_, err = executor.Run(context.Background(), initialization.AnsibleRunRequest{BundleDir: bundle, Playbook: "playbook.yaml", SysboxURL: "http://sysbox", Topology: "box", Nodes: []string{"web"}, Timeout: time.Second})
	require.ErrorContains(t, err, "execute ansible-playbook")
	assertNoWorkDirs(t, root)
}

type runRecord struct {
	Argv          []string          `json:"argv"`
	Env           map[string]string `json:"env"`
	Inventory     map[string]any    `json:"inventory"`
	Values        map[string]any    `json:"values"`
	Config        string            `json:"config"`
	WorkMode      int               `json:"work_mode"`
	InventoryMode int               `json:"inventory_mode"`
	VarsMode      int               `json:"vars_mode"`
}

func writeFakeAnsible(t *testing.T, root, runBody string) string {
	t.Helper()
	return writeExecutable(t, filepath.Join(root, "ansible-playbook-"+strings.ReplaceAll(t.Name(), "/", "-")), "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then printf 'ansible-playbook [core 2.21.2]\\n'; exit 0; fi\n"+runBody+"\n")
}

func writeExecutable(t *testing.T, name, body string) string {
	t.Helper()
	require.NoError(t, os.WriteFile(name, []byte(body), 0o700))
	return name
}

func makePluginDir(t *testing.T, root string) string {
	t.Helper()
	require.NoError(t, os.Chmod(root, 0o700))
	dir := filepath.Join(root, "plugins")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	return dir
}

func executorFixture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	bundle := filepath.Join(root, "bundle")
	require.NoError(t, os.Mkdir(bundle, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(bundle, "playbook.yaml"), []byte("- hosts: all\n"), 0o600))
	return root, bundle
}

func assertNoWorkDirs(t *testing.T, root string) {
	t.Helper()
	entries, err := os.ReadDir(root)
	require.NoError(t, err)
	for _, entry := range entries {
		require.False(t, strings.HasPrefix(entry.Name(), workPrefix))
	}
}

func envPairs(values map[string]string) []string {
	result := make([]string, 0, len(values))
	for key, value := range values {
		result = append(result, key+"="+value)
	}
	return result
}

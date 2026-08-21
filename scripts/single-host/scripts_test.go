package singlehost_test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCheckRejectsSymlinkRuntimeRoot(t *testing.T) {
	realRoot := t.TempDir()
	link := filepath.Join(t.TempDir(), "runtime")
	require.NoError(t, os.Symlink(realRoot, link))

	result := runScript(t, "check.sh", map[string]string{"CYBERFIELD_SINGLE_HOST_RUNTIME": link}, "runtime")
	require.Error(t, result.err)
	require.Contains(t, result.output, "symbolic link")
}

func TestHTTPReadinessRejectsListeningButUnhealthyService(t *testing.T) {
	tools := fakeTools(t)
	writeExecutable(t, filepath.Join(tools, "curl"), "#!/bin/sh\nexit 22\n")

	result := runScript(t, "check.sh", map[string]string{"PATH": tools + ":" + os.Getenv("PATH")}, "http", "http://127.0.0.1:1/v1/health")
	require.Error(t, result.err)
	require.Contains(t, result.output, "not ready")
}

func TestHTTPReadinessAcceptsHealthyService(t *testing.T) {
	tools := fakeTools(t)
	writeExecutable(t, filepath.Join(tools, "curl"), "#!/bin/sh\nprintf '%s' '{\"status\":\"ok\"}'\n")

	result := runScript(t, "check.sh", map[string]string{"PATH": tools + ":" + os.Getenv("PATH")}, "http", "http://127.0.0.1:1/v1/health")
	require.NoError(t, result.err, result.output)
}

func TestSelectPortSkipsExistingListener(t *testing.T) {
	tools := fakeTools(t)
	writeExecutable(t, filepath.Join(tools, "ss"), "#!/bin/sh\nprintf '%s\\n' 'LISTEN 0 4096 127.0.0.1:9880 0.0.0.0:*'\n")

	result := runScript(t, "check.sh", map[string]string{"PATH": tools + ":" + os.Getenv("PATH")}, "port", "9880", "9882")
	require.NoError(t, result.err, result.output)
	require.Equal(t, "9881", strings.TrimSpace(result.output))
}

func TestStartSelectsAndPropagatesPostgresHostPort(t *testing.T) {
	raw, err := os.ReadFile("start.sh")
	require.NoError(t, err)
	script := string(raw)
	require.Contains(t, script, `postgres_port=$("$check" port`)
	require.Contains(t, script, `CYBERFIELD_POSTGRES_HOST_PORT=$postgres_port docker compose`)
	require.Contains(t, script, `127.0.0.1:$postgres_port/cyberfield`)
	require.Contains(t, script, `127.0.0.1:$postgres_port/sysbox`)
	require.Contains(t, script, `record-container pending "$compose_project" postgres "$compose_owner"`)
	require.Contains(t, script, `CYBERFIELD_SINGLE_HOST_OWNER=$compose_owner`)
}

func TestStartAllowsAContainerReachableSysboxListenAddress(t *testing.T) {
	raw, err := os.ReadFile("start.sh")
	require.NoError(t, err)
	script := string(raw)
	require.Contains(t, script, `sysbox_listen_address=${CYBERFIELD_SINGLE_HOST_SYSBOX_LISTEN_ADDRESS:-127.0.0.1}`)
	require.Contains(t, script, `sysbox_url=${CYBERFIELD_SINGLE_HOST_SYSBOX_URL:-http://$sysbox_listen_address:$sysbox_port}`)
	require.Contains(t, script, `listen: "$sysbox_listen_address:$sysbox_port"`)
}

func TestStartUsesPrivateTrustedAnsibleEntrypoint(t *testing.T) {
	raw, err := os.ReadFile("start.sh")
	require.NoError(t, err)
	script := string(raw)
	require.Contains(t, script, "umask 077")
	require.Contains(t, script, `CYBERFIELD_SINGLE_HOST_TRUSTED_ROOT`)
	require.Contains(t, script, `install -m 0600 "$plugin_source" "$plugin_binary"`)
	require.Contains(t, script, `install -m 0700 "$ansible_source" "$ansible_binary"`)
	require.Contains(t, script, `CYBERFIELD_ANSIBLE_PLAYBOOK=$ansible_binary`)
	require.Contains(t, script, `CYBERFIELD_ANSIBLE_PLUGIN_DIRECTORY=$plugin_root`)
	require.Contains(t, script, `CYBERFIELD_ANSIBLE_TEMP_DIRECTORY=$ansible_work_root`)
	require.Contains(t, script, `export CYBERFIELD_ANSIBLE_PLAYBOOK='$ansible_binary'`)
	require.Contains(t, script, `export CYBERFIELD_INITIALIZATION_E2E_TRUSTED_ROOT='$trusted_root'`)
	require.Contains(t, script, `export CYBERFIELD_TEST_DATABASE_URL='$database_url'`)
}

func TestVerifyWritesPrivateGateLogs(t *testing.T) {
	raw, err := os.ReadFile("verify.sh")
	require.NoError(t, err)
	require.Contains(t, string(raw), "umask 077")
	require.Contains(t, string(raw), `chmod 600 "$log"`)
}

func TestIngressGateAuthenticatesLowLevelControlPlaneRequests(t *testing.T) {
	raw, err := os.ReadFile("ingress-gate.sh")
	require.NoError(t, err)
	script := string(raw)
	require.Contains(t, script, `admin_token=${CYBERFIELD_ADMIN_TOKEN:-}`)
	require.Contains(t, script, `Authorization: Bearer $admin_token`)
	require.NotContains(t, script, "\ncurl -fsS \"$api/v1/sandboxes/")
}

func TestIngressGateResolvesPeerCIDRFromAControlPlaneLease(t *testing.T) {
	raw, err := os.ReadFile("ingress-gate.sh")
	require.NoError(t, err)
	script := string(raw)
	require.NotContains(t, script, "CYBERFIELD_INGRESS_PEER_CIDR")
	require.Contains(t, script, `"$api/v1/sandboxes/$peer_sandbox/access-leases"`)
	require.Contains(t, script, `peer_cidr=$(awk -F'= ' '/^AllowedIPs = /{print $2; exit}' "$peer_profile_file")`)
	require.Contains(t, script, `[ "$peer_cidr" != "$target_cidr" ]`)
	require.Contains(t, script, `wait_state "$peer_lease" revoked`)
}

func TestIngressGateRejectsASecondProfileDownloadBeforeRunnerStartup(t *testing.T) {
	raw, err := os.ReadFile("ingress-gate.sh")
	require.NoError(t, err)
	script := string(raw)
	firstDownload := strings.Index(script, `X-CyberField-Profile-Token: $token`)
	secondDownload := strings.Index(script[firstDownload+1:], `X-CyberField-Profile-Token: $token`)
	runnerStartup := strings.Index(script, `wg-quick up "$profile_file"`)
	require.GreaterOrEqual(t, firstDownload, 0)
	require.GreaterOrEqual(t, secondDownload, 0)
	require.Greater(t, runnerStartup, firstDownload+secondDownload+1)
	require.Contains(t, script, `[ "$code" = 410 ] || fail "profile was not single-use immediately after download (second download HTTP $code)"`)
	require.NotContains(t, script, `/profile/$token`)
}

func TestIngressGateProvesRunnerCannotReachAListeningHostService(t *testing.T) {
	raw, err := os.ReadFile("ingress-gate.sh")
	require.NoError(t, err)
	script := string(raw)
	require.Contains(t, script, `python3 -m http.server "$host_probe_port" --bind "$gateway_host"`)
	require.Contains(t, script, `--directory "$host_probe_root"`)
	require.Contains(t, script, `ip netns exec "$ns" curl --connect-timeout 3 --max-time 5 -fsS "http://$gateway_host:$host_probe_port/"`)
	require.Contains(t, script, `fail "host-local service unexpectedly reachable through WireGuard"`)
	require.Less(t,
		strings.Index(script, `curl --connect-timeout 5 --max-time 10 -fsS "http://$target_host/"`),
		strings.Index(script, `curl --connect-timeout 3 --max-time 5 -fsS "http://$gateway_host:$host_probe_port/"`),
		"the positive Sandbox request must establish the tunnel before the host-input denial assertion",
	)
}

func TestIngressGateAllowsDistinctRunnerTransportSubnets(t *testing.T) {
	raw, err := os.ReadFile("ingress-gate.sh")
	require.NoError(t, err)
	script := string(raw)
	require.Contains(t, script, `transport_host=${CYBERFIELD_INGRESS_TRANSPORT_HOST:-192.0.2.1/30}`)
	require.Contains(t, script, `transport_runner=${CYBERFIELD_INGRESS_TRANSPORT_RUNNER:-192.0.2.2/30}`)
	require.Contains(t, script, `transport_endpoint=${transport_host%/*}`)
	require.Contains(t, script, `Endpoint = $transport_endpoint:51820`)
	require.Contains(t, script, `ip address add "$transport_host" dev "$host_veth"`)
	require.Contains(t, script, `ip address add "$transport_runner" dev "$runner_veth"`)
}

func TestStartBuildsCurrentWorkspaceBinaries(t *testing.T) {
	raw, err := os.ReadFile("start.sh")
	require.NoError(t, err)
	script := string(raw)
	require.NotContains(t, script, `if [ ! -x "$sysbox_binary" ]`)
	require.NotContains(t, script, `if [ ! -x "$cyberfield_binary" ]`)
	require.Contains(t, script, `go build -o "$sysbox_binary" ./cmd/sysbox`)
	require.Contains(t, script, `go build -o "$cyberfield_binary" ./cmd/cyberfieldd`)
}

func TestStartDetachesLongRunningServicesFromLauncherSession(t *testing.T) {
	raw, err := os.ReadFile("start.sh")
	require.NoError(t, err)
	script := string(raw)
	require.Equal(t, 3, strings.Count(script, `nohup setsid`))
	require.Equal(t, 3, strings.Count(script, `</dev/null >"$runtime_root/logs/`))
}

func TestStartAdvertisesDockerNetworkCapabilities(t *testing.T) {
	raw, err := os.ReadFile("start.sh")
	require.NoError(t, err)
	require.Contains(t, string(raw), `agent_capabilities=docker,network,veth`)
	require.Contains(t, string(raw), `--capabilities "$agent_capabilities"`)
}

func TestStartEnablesHeterogeneousProvidersOnlyWhenExplicitlyCertified(t *testing.T) {
	raw, err := os.ReadFile("start.sh")
	require.NoError(t, err)
	script := string(raw)
	require.Contains(t, script, `CYBERFIELD_SINGLE_HOST_HETEROGENEOUS`)
	require.Contains(t, script, `docker,network,tap,veth,firecracker,kvm,libvirt,guest-exec,guest-files`)
	require.Contains(t, script, `binary: "$firecracker_binary"`)
	require.Contains(t, script, `kernel: "$firecracker_kernel"`)
	require.Contains(t, script, `workdir: "$firecracker_workdir"`)
}

func TestStartRefreshesAgentIdentityBeforeRegistration(t *testing.T) {
	raw, err := os.ReadFile("start.sh")
	require.NoError(t, err)
	script := string(raw)
	refresh := `rm -f -- "$identity"`
	register := `"$sysbox_binary" agent register`
	require.Contains(t, script, refresh)
	require.Less(t, strings.Index(script, refresh), strings.Index(script, register))
}

func TestProcessGuardRejectsMatchingOrphan(t *testing.T) {
	marker := "cyberfield-orphan-" + strconv.FormatInt(time.Now().UnixNano(), 10)
	process := exec.Command("bash", "-c", "exec -a '"+marker+"' sleep 30")
	require.NoError(t, process.Start())
	t.Cleanup(func() { _ = process.Process.Kill(); _, _ = process.Process.Wait() })

	result := runScript(t, "check.sh", nil, "no-process", marker)
	require.Error(t, result.err)
	require.Contains(t, result.output, "managed process is already running")
}

func TestProcessGuardAllowsUnrelatedProcesses(t *testing.T) {
	result := runScript(t, "check.sh", nil, "no-process", "cyberfield-absent-process-marker")
	require.NoError(t, result.err, result.output)
}

func TestStartRejectsOrphansFromTheSameRuntime(t *testing.T) {
	raw, err := os.ReadFile("start.sh")
	require.NoError(t, err)
	script := string(raw)
	require.Contains(t, script, `"$check" no-process "$sysbox_binary serve --config $runtime_root/sysbox.yaml"`)
	require.Contains(t, script, `"$check" no-process "$sysbox_binary agent start --identity $runtime_root/sysbox/agent-identity.json"`)
	require.Contains(t, script, `"$check" no-process "$cyberfield_binary all"`)
}

func TestRecordWritesPrivateOwnershipState(t *testing.T) {
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	result := runScript(t, "check.sh", map[string]string{"CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot}, "record", "cyberfieldd", strconv.Itoa(os.Getpid()), "scripts-test-owner")
	require.NoError(t, result.err, result.output)
	raw, err := os.ReadFile(filepath.Join(runtimeRoot, "cyberfieldd.pid"))
	require.NoError(t, err)
	require.Equal(t, fmt.Sprintf("%d\tscripts-test-owner\n", os.Getpid()), string(raw))
	info, err := os.Stat(filepath.Join(runtimeRoot, "cyberfieldd.pid"))
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestAgentReadinessRequiresMatchingFreshInventory(t *testing.T) {
	for _, tc := range []struct {
		name      string
		inventory string
		wantError bool
	}{
		{name: "matching fresh", inventory: `{"agent_id":"host-a","status":"fresh","stale":false}`},
		{name: "stale", inventory: `{"agent_id":"host-a","status":"stale","stale":true}`, wantError: true},
		{name: "wrong agent", inventory: `{"agent_id":"host-b","status":"fresh","stale":false}`, wantError: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tools := fakeTools(t)
			curl := "#!/bin/sh\ncase \"$*\" in *'/inventory') printf '%s' '" + tc.inventory + "' ;; *) printf '%s' '{\"id\":\"host-a\",\"status\":\"online\"}' ;; esac\n"
			writeExecutable(t, filepath.Join(tools, "curl"), curl)
			result := runScript(t, "check.sh", map[string]string{"PATH": tools + ":" + os.Getenv("PATH"), "CYBERFIELD_SINGLE_HOST_HTTP_TOKEN": "token"}, "agent", "http://sysbox", "host-a")
			if tc.wantError {
				require.Error(t, result.err, result.output)
			} else {
				require.NoError(t, result.err, result.output)
			}
		})
	}
}

func TestStartRefusesAnyExistingOwnershipRecord(t *testing.T) {
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	require.NoError(t, os.MkdirAll(runtimeRoot, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(runtimeRoot, "sysbox-api.pid"), []byte("1\towned\n"), 0o600))
	result := runScript(t, "start.sh", map[string]string{"CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot})
	require.Error(t, result.err)
	require.Contains(t, result.output, "ownership state already exists")
}

func TestContainerOwnershipIsRecordedAndStopUsesExactIdentity(t *testing.T) {
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	tools := fakeTools(t)
	logPath := filepath.Join(t.TempDir(), "docker.log")
	docker := `#!/bin/sh
printf '%s\n' "$*" >>"$DOCKER_TEST_LOG"
case "$*" in
  "inspect -f {{ index .Config.Labels \"com.docker.compose.project\" }} pg-123") printf '%s' 'cyberfield-single-host' ;;
  "inspect -f {{ index .Config.Labels \"com.docker.compose.service\" }} pg-123") printf '%s' 'postgres' ;;
  "inspect -f {{ index .Config.Labels \"io.cyberfield.single-host.owner\" }} pg-123") printf '%s' 'owner-123' ;;
esac
`
	writeExecutable(t, filepath.Join(tools, "docker"), docker)
	record := runScript(t, "check.sh", map[string]string{"CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot}, "record-container", "pg-123", "cyberfield-single-host", "postgres", "owner-123")
	require.NoError(t, record.err, record.output)
	result := runScript(t, "stop.sh", map[string]string{"PATH": tools + ":" + os.Getenv("PATH"), "DOCKER_TEST_LOG": logPath, "CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot})
	require.NoError(t, result.err, result.output)
	raw, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(raw), "stop pg-123")
	require.Contains(t, string(raw), "rm pg-123")
	require.NotContains(t, string(raw), "compose -p")
}

func TestStopResolvesPendingContainerOnlyByUniqueOwner(t *testing.T) {
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	tools := fakeTools(t)
	logPath := filepath.Join(t.TempDir(), "docker.log")
	docker := `#!/bin/sh
printf '%s\n' "$*" >>"$DOCKER_TEST_LOG"
case "$*" in
  "ps -aq --filter label=com.docker.compose.project=cyberfield-single-host --filter label=com.docker.compose.service=postgres --filter label=io.cyberfield.single-host.owner=owner-pending") printf '%s' 'pg-pending' ;;
  "inspect -f {{ index .Config.Labels \"com.docker.compose.project\" }} pg-pending") printf '%s' 'cyberfield-single-host' ;;
  "inspect -f {{ index .Config.Labels \"com.docker.compose.service\" }} pg-pending") printf '%s' 'postgres' ;;
  "inspect -f {{ index .Config.Labels \"io.cyberfield.single-host.owner\" }} pg-pending") printf '%s' 'owner-pending' ;;
esac
`
	writeExecutable(t, filepath.Join(tools, "docker"), docker)
	record := runScript(t, "check.sh", map[string]string{"CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot}, "record-container", "pending", "cyberfield-single-host", "postgres", "owner-pending")
	require.NoError(t, record.err, record.output)
	result := runScript(t, "stop.sh", map[string]string{"PATH": tools + ":" + os.Getenv("PATH"), "DOCKER_TEST_LOG": logPath, "CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot})
	require.NoError(t, result.err, result.output)
	raw, err := os.ReadFile(logPath)
	require.NoError(t, err)
	require.Contains(t, string(raw), "stop pg-pending")
	require.Contains(t, string(raw), "rm pg-pending")
}

func TestStopPreservesPendingOwnershipWhenDockerQueryFails(t *testing.T) {
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	tools := fakeTools(t)
	writeExecutable(t, filepath.Join(tools, "docker"), "#!/bin/sh\nexit 1\n")
	record := runScript(t, "check.sh", map[string]string{"CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot}, "record-container", "pending", "cyberfield-single-host", "postgres", "owner-pending")
	require.NoError(t, record.err, record.output)
	result := runScript(t, "stop.sh", map[string]string{"PATH": tools + ":" + os.Getenv("PATH"), "CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot})
	require.Error(t, result.err)
	require.Contains(t, result.output, "cannot query pending PostgreSQL container")
	_, err := os.Stat(filepath.Join(runtimeRoot, "postgres.container"))
	require.NoError(t, err, "the unique owner intent must survive an infrastructure query failure")
}

func TestStopDoesNotSignalPIDWhoseIdentityChanged(t *testing.T) {
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	require.NoError(t, os.MkdirAll(runtimeRoot, 0o700))
	process := exec.Command("sleep", "30")
	require.NoError(t, process.Start())
	t.Cleanup(func() { _ = process.Process.Kill(); _, _ = process.Process.Wait() })
	require.NoError(t, os.WriteFile(filepath.Join(runtimeRoot, "cyberfieldd.pid"), []byte(fmt.Sprintf("%d\tnot-the-command\n", process.Process.Pid)), 0o600))

	result := runScript(t, "stop.sh", map[string]string{"CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot})
	require.Error(t, result.err)
	require.Contains(t, result.output, "identity mismatch")
	require.NoError(t, process.Process.Signal(syscall.Signal(0)))
}

func TestStopSignalsOwnedPID(t *testing.T) {
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	require.NoError(t, os.MkdirAll(runtimeRoot, 0o700))
	process := exec.Command("bash", "-c", "exec -a cyberfield-single-host-test sleep 30")
	require.NoError(t, process.Start())
	t.Cleanup(func() { _ = process.Process.Kill(); _, _ = process.Process.Wait() })
	done := make(chan error, 1)
	go func() { done <- process.Wait() }()
	require.NoError(t, os.WriteFile(filepath.Join(runtimeRoot, "cyberfieldd.pid"), []byte(fmt.Sprintf("%d\tcyberfield-single-host-test\n", process.Process.Pid)), 0o600))

	result := runScript(t, "stop.sh", map[string]string{"CYBERFIELD_SINGLE_HOST_RUNTIME": runtimeRoot})
	require.NoError(t, result.err, result.output)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("owned process was not stopped")
	}
}

func TestStopForceKillsOwnedPIDThatIgnoresTerm(t *testing.T) {
	runtimeRoot := filepath.Join(t.TempDir(), "runtime")
	require.NoError(t, os.MkdirAll(runtimeRoot, 0o700))
	process := exec.Command("bash", "-c", "exec -a cyberfield-ignore-term bash -c 'trap \"\" TERM; while :; do sleep 1; done'")
	require.NoError(t, process.Start())
	t.Cleanup(func() { _ = process.Process.Kill(); _, _ = process.Process.Wait() })
	done := make(chan error, 1)
	go func() { done <- process.Wait() }()
	require.NoError(t, os.WriteFile(filepath.Join(runtimeRoot, "sysbox-api.pid"), []byte(fmt.Sprintf("%d\tcyberfield-ignore-term\n", process.Process.Pid)), 0o600))

	result := runScript(t, "stop.sh", map[string]string{
		"CYBERFIELD_SINGLE_HOST_RUNTIME":      runtimeRoot,
		"CYBERFIELD_SINGLE_HOST_STOP_TIMEOUT": "1",
	})
	require.NoError(t, result.err, result.output)
	require.Contains(t, result.output, "force-stopped owned sysbox-api")
	<-done
	_, err := os.Stat(filepath.Join(runtimeRoot, "sysbox-api.pid"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

type scriptResult struct {
	output string
	err    error
}

func runScript(t *testing.T, name string, env map[string]string, args ...string) scriptResult {
	t.Helper()
	path, err := filepath.Abs(filepath.Join(".", name))
	require.NoError(t, err)
	cmd := exec.Command("sh", append([]string{path}, args...)...)
	cmd.Env = os.Environ()
	for key, value := range env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	output, runErr := cmd.CombinedOutput()
	return scriptResult{output: string(output), err: runErr}
}

func fakeTools(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	writeExecutable(t, filepath.Join(dir, "dirname"), "#!/bin/sh\n/usr/bin/dirname \"$@\"\n")
	return dir
}

func writeExecutable(t *testing.T, path, content string) {
	t.Helper()
	require.NoError(t, os.WriteFile(path, []byte(content), 0o700))
}

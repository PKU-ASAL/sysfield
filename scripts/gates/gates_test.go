package gates_test

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGatesHaveValidShellSyntax(t *testing.T) {
	for _, name := range []string{"ingress-gate.sh", "ingress-prereq.sh", "destroy-gate.sh"} {
		t.Run(name, func(t *testing.T) {
			output, err := exec.Command("sh", "-n", name).CombinedOutput()
			require.NoErrorf(t, err, "%s: %s", name, output)
		})
	}
}

func TestDestroyGateRequiresExplicitSandboxAndVerifiesTopologyGone(t *testing.T) {
	raw, err := os.ReadFile("destroy-gate.sh")
	require.NoError(t, err)
	script := string(raw)
	require.Contains(t, script, `sandbox=${CYBERFIELD_DESTROY_SANDBOX:-}`)
	require.Contains(t, script, "set CYBERFIELD_DESTROY_SANDBOX to an explicit Sandbox ID")
	require.Contains(t, script, `POST "$api/v1/sandboxes/$sandbox/destroy"`)
	require.Contains(t, script, "topology metadata still exists (HTTP")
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

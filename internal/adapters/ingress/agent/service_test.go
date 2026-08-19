package agent

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type serialCommandRunner struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once

	mu    sync.Mutex
	calls int
}

func TestOSCommandRunnerPassesOnlyNetAdminAsAmbientCapability(t *testing.T) {
	command := newOSCommand(context.Background(), "true")
	if command.SysProcAttr == nil {
		t.Fatal("network command has no process capability configuration")
	}
	if len(command.SysProcAttr.AmbientCaps) != 1 || command.SysProcAttr.AmbientCaps[0] != 12 {
		t.Fatalf("ambient capabilities = %v, want only CAP_NET_ADMIN", command.SysProcAttr.AmbientCaps)
	}
}

func (r *serialCommandRunner) Run(context.Context, string, ...string) ([]byte, error) {
	r.mu.Lock()
	r.calls++
	r.mu.Unlock()
	r.once.Do(func() {
		close(r.started)
		<-r.release
	})
	return nil, nil
}

func (r *serialCommandRunner) callCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls
}

func TestLinuxHelperSerializesCompleteMutations(t *testing.T) {
	runner := &serialCommandRunner{started: make(chan struct{}), release: make(chan struct{})}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield"}
	apply := ApplyRequest{
		LeaseID:         "lease-1",
		ClientPublicKey: "client-key",
		ClientAddress:   netip.MustParsePrefix("10.250.0.2/32"),
		SandboxCIDR:     netip.MustParsePrefix("10.0.0.0/24"),
	}
	revoke := RevokeRequest{
		LeaseID:         "lease-2",
		ClientPublicKey: "other-key",
		ClientAddress:   netip.MustParsePrefix("10.250.0.3/32"),
		SandboxCIDR:     netip.MustParsePrefix("10.0.1.0/24"),
	}

	applyDone := make(chan error, 1)
	go func() {
		_, err := helper.Apply(context.Background(), apply)
		applyDone <- err
	}()
	<-runner.started

	revokeDone := make(chan error, 1)
	go func() {
		_, err := helper.Revoke(context.Background(), revoke)
		revokeDone <- err
	}()

	time.Sleep(50 * time.Millisecond)
	if got := runner.callCount(); got != 1 {
		t.Fatalf("second mutation interleaved while apply was blocked: got %d command calls", got)
	}
	close(runner.release)
	if err := <-applyDone; err != nil {
		t.Fatal(err)
	}
	if err := <-revokeDone; err != nil {
		t.Fatal(err)
	}
}

func TestLinuxHelperStaleRevokePreservesReusedPeerAndClientRoute(t *testing.T) {
	runner := &recordingCommandRunner{}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", RunnerClientPool: "10.250.0.0/24", SandboxAddressSpace: "10.0.0.0/8", SandboxPrefixBits: 24}
	oldRequest := ApplyRequest{LeaseID: "lease-old", SandboxID: "sandbox-old", ClientPublicKey: "shared-key", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.0.0.0/24")}
	newRequest := ApplyRequest{LeaseID: "lease-new", SandboxID: "sandbox-new", ClientPublicKey: "shared-key", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.0.1.0/24")}
	require.NoError(t, applyHelper(t, helper, newRequest))
	start := len(runner.log)

	_, err := helper.Revoke(context.Background(), RevokeRequest{LeaseID: "lease-old", ClientPublicKey: "shared-key", ClientAddress: oldRequest.ClientAddress, SandboxCIDR: oldRequest.SandboxCIDR})
	require.NoError(t, err)
	commands := strings.Join(runner.log[start:], "\n")
	require.NotContains(t, commands, "wg set wg-cyberfield peer shared-key remove")
	require.NotContains(t, commands, "ip route del 10.250.0.2/32 dev wg-cyberfield")
}

func TestLinuxHelperRejectsStaleApplyBeforeMutatingReusedClient(t *testing.T) {
	runner := &recordingCommandRunner{}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", RunnerClientPool: "10.250.0.0/24", SandboxAddressSpace: "10.0.0.0/8", SandboxPrefixBits: 24}
	current := ApplyRequest{LeaseID: "lease-new", SandboxID: "sandbox-new", ClientPublicKey: "new-key", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.0.1.0/24")}
	stale := ApplyRequest{LeaseID: "lease-old", SandboxID: "sandbox-old", ClientPublicKey: "old-key", ClientAddress: current.ClientAddress, SandboxCIDR: netip.MustParsePrefix("10.0.0.0/24")}
	require.NoError(t, applyHelper(t, helper, current))
	start := len(runner.log)

	_, err := helper.Apply(context.Background(), stale)
	require.ErrorContains(t, err, "owned by lease-new")
	require.Empty(t, runner.log[start:], "a stale Apply must fail before privileged network commands")

	_, err = helper.Revoke(context.Background(), RevokeRequest{LeaseID: stale.LeaseID, ClientPublicKey: stale.ClientPublicKey, ClientAddress: stale.ClientAddress, SandboxCIDR: stale.SandboxCIDR})
	require.NoError(t, err)
	commands := strings.Join(runner.log[start:], "\n")
	require.NotContains(t, commands, "ip route del 10.250.0.2/32 dev wg-cyberfield")
}

func TestLinuxHelperOwnershipFencingSurvivesAgentRestart(t *testing.T) {
	stateFile := filepath.Join(t.TempDir(), "ownership.json")
	firstRunner := &recordingCommandRunner{}
	first := &LinuxHelper{Runner: firstRunner, Interface: "wg-cyberfield", RunnerClientPool: "10.250.0.0/24", SandboxAddressSpace: "10.0.0.0/8", SandboxPrefixBits: 24, OwnershipStateFile: stateFile}
	require.NoError(t, first.LoadOwnershipState())
	newRequest := ApplyRequest{LeaseID: "lease-new", SandboxID: "sandbox-new", ClientPublicKey: "shared-key", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.0.1.0/24")}
	require.NoError(t, applyHelper(t, first, newRequest))

	restartedRunner := &recordingCommandRunner{}
	restarted := &LinuxHelper{Runner: restartedRunner, Interface: "wg-cyberfield", OwnershipStateFile: stateFile}
	require.NoError(t, restarted.LoadOwnershipState())
	_, err := restarted.Revoke(context.Background(), RevokeRequest{LeaseID: "lease-old", ClientPublicKey: "shared-key", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.0.0.0/24")})
	require.NoError(t, err)
	commands := strings.Join(restartedRunner.log, "\n")
	require.NotContains(t, commands, "wg set wg-cyberfield peer shared-key remove")
	require.NotContains(t, commands, "ip route del 10.250.0.2/32 dev wg-cyberfield")
}

func applyHelper(t *testing.T, helper *LinuxHelper, request ApplyRequest) error {
	t.Helper()
	_, err := helper.Apply(context.Background(), request)
	return err
}

type readinessCommandRunner struct {
	outputs map[string][]byte
	errors  map[string]error
}

type recordingCommandRunner struct {
	calls int
	log   []string
}

type missingRouteCommandRunner struct {
	recordingCommandRunner
}

func (r *missingRouteCommandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	if name == "ip" && strings.Join(args, " ") == "route del 10.251.0.2/32 dev wg-cyberfield" {
		r.recordingCommandRunner.Run(ctx, name, args...)
		return []byte("RTNETLINK answers: No such process"), errors.New("exit status 2")
	}
	return r.recordingCommandRunner.Run(ctx, name, args...)
}

func (r *recordingCommandRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.calls++
	r.log = append(r.log, name+" "+strings.Join(args, " "))
	return nil, nil
}

type forwardingCommandRunner struct {
	value    string
	writeErr error
	calls    []string
}

type inputFirewallCommandRunner struct {
	forwardingCommandRunner
	chainCreated bool
	jumpAttached bool
	jumpFirst    bool
	chainRules   []string
	dockerRules  []string
	failCommand  string
}

func (r *inputFirewallCommandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	command := name + " " + strings.Join(args, " ")
	if command == r.failCommand {
		r.calls = append(r.calls, command)
		return []byte("injected failure"), errors.New("exit status 1")
	}
	var dockerDeletePosition int
	if _, err := fmt.Sscanf(command, "iptables -w -D DOCKER-USER %d", &dockerDeletePosition); err == nil {
		r.calls = append(r.calls, command)
		if dockerDeletePosition < 1 || dockerDeletePosition > len(r.dockerRules) {
			return nil, errors.New("exit status 1")
		}
		index := dockerDeletePosition - 1
		r.dockerRules = append(r.dockerRules[:index], r.dockerRules[index+1:]...)
		return nil, nil
	}
	switch command {
	case "iptables -w -N CYBERFIELD-INGRESS-INPUT":
		r.calls = append(r.calls, command)
		if r.chainCreated {
			return []byte("iptables: Chain already exists."), errors.New("exit status 1")
		}
		r.chainCreated = true
		return nil, nil
	case "iptables -w -C INPUT -j CYBERFIELD-INGRESS-INPUT":
		r.calls = append(r.calls, command)
		if !r.jumpAttached {
			return nil, errors.New("exit status 1")
		}
		return nil, nil
	case "iptables -w -S INPUT":
		r.calls = append(r.calls, command)
		if r.jumpFirst {
			return []byte("-P INPUT ACCEPT\n-A INPUT -j CYBERFIELD-INGRESS-INPUT\n"), nil
		}
		if r.jumpAttached {
			return []byte("-P INPUT ACCEPT\n-A INPUT -p tcp --dport 22 -j ACCEPT\n-A INPUT -j CYBERFIELD-INGRESS-INPUT\n"), nil
		}
		return []byte("-P INPUT ACCEPT\n"), nil
	case "iptables -w -D INPUT -j CYBERFIELD-INGRESS-INPUT":
		r.calls = append(r.calls, command)
		r.jumpAttached = false
		r.jumpFirst = false
		return nil, nil
	case "iptables -w -I INPUT 1 -j CYBERFIELD-INGRESS-INPUT":
		r.calls = append(r.calls, command)
		r.jumpAttached = true
		r.jumpFirst = true
		return nil, nil
	case "iptables -w -S CYBERFIELD-INGRESS-INPUT":
		r.calls = append(r.calls, command)
		if r.chainRules != nil {
			var output strings.Builder
			output.WriteString("-N CYBERFIELD-INGRESS-INPUT\n")
			for _, rule := range r.chainRules {
				fmt.Fprintf(&output, "-A CYBERFIELD-INGRESS-INPUT %s\n", rule)
			}
			return []byte(output.String()), nil
		}
		return []byte("-N CYBERFIELD-INGRESS-INPUT\n"), nil
	case "iptables -w -I CYBERFIELD-INGRESS-INPUT 1 -i wg-cyberfield -j DROP":
		r.calls = append(r.calls, command)
		r.chainRules = append([]string{"-i wg-cyberfield -j DROP"}, r.chainRules...)
		return nil, nil
	case "iptables -w -D CYBERFIELD-INGRESS-INPUT 2":
		r.calls = append(r.calls, command)
		if len(r.chainRules) < 2 {
			return nil, errors.New("exit status 1")
		}
		r.chainRules = append(r.chainRules[:1], r.chainRules[2:]...)
		return nil, nil
	case "iptables -w -S DOCKER-USER":
		r.calls = append(r.calls, command)
		var output strings.Builder
		output.WriteString("-N DOCKER-USER\n")
		for _, rule := range r.dockerRules {
			fmt.Fprintf(&output, "-A DOCKER-USER %s\n", rule)
		}
		return []byte(output.String()), nil
	case "iptables -w -I DOCKER-USER 1 -j CYBERFIELD-INGRESS":
		r.calls = append(r.calls, command)
		r.dockerRules = append([]string{"-j CYBERFIELD-INGRESS"}, r.dockerRules...)
		return nil, nil
	default:
		return r.forwardingCommandRunner.Run(ctx, name, args...)
	}
}

func (r *forwardingCommandRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	command := name + " " + strings.Join(args, " ")
	r.calls = append(r.calls, command)
	switch command {
	case "sysctl -n net.ipv4.ip_forward":
		return []byte(r.value + "\n"), nil
	case "sysctl -w net.ipv4.ip_forward=1":
		if r.writeErr != nil {
			return []byte("sysctl: permission denied on key net.ipv4.ip_forward: Read-only file system"), r.writeErr
		}
	}
	return nil, nil
}

func TestLinuxHelperDoesNotWriteForwardingWhenAlreadyEnabled(t *testing.T) {
	runner := &forwardingCommandRunner{value: "1"}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820}

	if err := helper.EnsureInterface(context.Background()); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(runner.calls, "\n")
	if !strings.Contains(joined, "sysctl -n net.ipv4.ip_forward") {
		t.Fatalf("forwarding was not inspected: %s", joined)
	}
	if strings.Contains(joined, "sysctl -w net.ipv4.ip_forward=1") {
		t.Fatalf("already-enabled forwarding was written: %s", joined)
	}
}

func TestLinuxHelperReportsFailureToEnableForwarding(t *testing.T) {
	runner := &forwardingCommandRunner{value: "0", writeErr: errors.New("exit status 1")}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820}

	err := helper.EnsureInterface(context.Background())
	if err == nil || !strings.Contains(err.Error(), "enable IPv4 forwarding") || !strings.Contains(err.Error(), "Read-only file system") {
		t.Fatalf("expected actionable forwarding error, got %v", err)
	}
}

func TestLinuxHelperReconcilesHostInputDefaultDenyIdempotently(t *testing.T) {
	runner := &inputFirewallCommandRunner{forwardingCommandRunner: forwardingCommandRunner{value: "1"}}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820}

	if err := helper.EnsureInterface(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := helper.EnsureInterface(context.Background()); err != nil {
		t.Fatal(err)
	}

	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"iptables -w -N CYBERFIELD-INGRESS-INPUT",
		"iptables -w -I INPUT 1 -j CYBERFIELD-INGRESS-INPUT",
		"iptables -w -I CYBERFIELD-INGRESS-INPUT 1 -i wg-cyberfield -j DROP",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing host input policy command %q in:\n%s", want, joined)
		}
	}
	if got := strings.Count(joined, "iptables -w -I INPUT 1 -j CYBERFIELD-INGRESS-INPUT"); got != 1 {
		t.Fatalf("host input jump inserted %d times, want 1:\n%s", got, joined)
	}
	if got := strings.Count(joined, "iptables -w -I CYBERFIELD-INGRESS-INPUT 1 -i wg-cyberfield -j DROP"); got != 1 {
		t.Fatalf("host input default drop inserted %d times, want 1:\n%s", got, joined)
	}
}

func TestLinuxHelperMovesHostInputChainToFirstRule(t *testing.T) {
	runner := &inputFirewallCommandRunner{
		forwardingCommandRunner: forwardingCommandRunner{value: "1"},
		chainCreated:            true,
		jumpAttached:            true,
	}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820}

	if err := helper.EnsureInterface(context.Background()); err != nil {
		t.Fatal(err)
	}

	joined := strings.Join(runner.calls, "\n")
	insert := strings.Index(joined, "iptables -w -I INPUT 1 -j CYBERFIELD-INGRESS-INPUT")
	deleteOld := strings.Index(joined, "iptables -w -D INPUT 3")
	if insert < 0 || deleteOld <= insert {
		t.Fatalf("misplaced host input jump was not moved to rule 1:\n%s", joined)
	}
}

func TestLinuxHelperRemovesRulesAfterHostInputGuard(t *testing.T) {
	runner := &inputFirewallCommandRunner{
		forwardingCommandRunner: forwardingCommandRunner{value: "1"},
		chainCreated:            true,
		jumpAttached:            true,
		jumpFirst:               true,
		chainRules: []string{
			"-i wg-cyberfield -j DROP",
			"-j ACCEPT",
		},
	}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820}

	if err := helper.EnsureInterface(context.Background()); err != nil {
		t.Fatal(err)
	}

	joined := strings.Join(runner.calls, "\n")
	if !strings.Contains(joined, "iptables -w -D CYBERFIELD-INGRESS-INPUT 2") {
		t.Fatalf("misplaced host input drop was not moved to the terminal rule:\n%s", joined)
	}
	require.Equal(t, []string{"-i wg-cyberfield -j DROP"}, runner.chainRules)
}

func TestLinuxHelperInstallsHostInputGuardBeforeEnablingWireGuard(t *testing.T) {
	runner := &inputFirewallCommandRunner{forwardingCommandRunner: forwardingCommandRunner{value: "1"}}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820}

	require.NoError(t, helper.EnsureInterface(context.Background()))

	joined := strings.Join(runner.calls, "\n")
	guard := strings.Index(joined, "iptables -w -I CYBERFIELD-INGRESS-INPUT 1 -i wg-cyberfield -j DROP")
	linkUp := strings.Index(joined, "ip link set dev wg-cyberfield up")
	require.GreaterOrEqual(t, guard, 0)
	require.GreaterOrEqual(t, linkUp, 0)
	require.Less(t, guard, linkUp, "host INPUT guard must be effective before WireGuard is enabled")
}

func TestLinuxHelperRemovesEveryUnexpectedHostInputRuleWithoutDroppingGuard(t *testing.T) {
	runner := &inputFirewallCommandRunner{
		forwardingCommandRunner: forwardingCommandRunner{value: "1"},
		chainCreated:            true,
		jumpAttached:            true,
		jumpFirst:               true,
		chainRules: []string{
			"-p tcp --dport 22 -j ACCEPT",
			"-i wg-cyberfield -j DROP",
			"-i wg-cyberfield -j DROP",
		},
	}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820}

	require.NoError(t, helper.EnsureInterface(context.Background()))
	require.Equal(t, []string{"-i wg-cyberfield -j DROP"}, runner.chainRules)

	joined := strings.Join(runner.calls, "\n")
	insert := strings.Index(joined, "iptables -w -I CYBERFIELD-INGRESS-INPUT 1 -i wg-cyberfield -j DROP")
	deleteRule := strings.Index(joined, "iptables -w -D CYBERFIELD-INGRESS-INPUT 2")
	require.GreaterOrEqual(t, insert, 0)
	require.Greater(t, deleteRule, insert, "stale rules must only be deleted after a protective DROP is first")
}

func TestLinuxHelperKeepsHostInputGuardWhenLaterInitializationFails(t *testing.T) {
	runner := &inputFirewallCommandRunner{
		forwardingCommandRunner: forwardingCommandRunner{value: "1"},
		failCommand:             "nft add table inet cyberfield",
	}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820}

	err := helper.EnsureInterface(context.Background())
	require.ErrorContains(t, err, "initialize ingress firewall")
	require.Equal(t, []string{"-i wg-cyberfield -j DROP"}, runner.chainRules)

	joined := strings.Join(runner.calls, "\n")
	require.Less(t,
		strings.Index(joined, "iptables -w -I CYBERFIELD-INGRESS-INPUT 1 -i wg-cyberfield -j DROP"),
		strings.Index(joined, "nft add table inet cyberfield"),
	)
}

func TestLinuxHelperDisablesWireGuardWhenHostInputPolicyCannotAttach(t *testing.T) {
	runner := &inputFirewallCommandRunner{
		forwardingCommandRunner: forwardingCommandRunner{value: "1"},
		failCommand:             "iptables -w -I INPUT 1 -j CYBERFIELD-INGRESS-INPUT",
	}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820}

	err := helper.EnsureInterface(context.Background())
	require.ErrorContains(t, err, "attach ingress host input chain")
	require.Contains(t, runner.calls, "ip link set dev wg-cyberfield down")
	require.NotContains(t, runner.calls, "ip link set dev wg-cyberfield up")
}

func TestLinuxHelperMovesForwardingJumpFirstAndRemovesDuplicates(t *testing.T) {
	runner := &inputFirewallCommandRunner{
		forwardingCommandRunner: forwardingCommandRunner{value: "1"},
		dockerRules: []string{
			"-j ACCEPT",
			"-j CYBERFIELD-INGRESS",
			"-j CYBERFIELD-INGRESS",
		},
	}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820}

	require.NoError(t, helper.EnsureInterface(context.Background()))
	require.Equal(t, []string{"-j CYBERFIELD-INGRESS", "-j ACCEPT"}, runner.dockerRules)

	joined := strings.Join(runner.calls, "\n")
	insert := strings.Index(joined, "iptables -w -I DOCKER-USER 1 -j CYBERFIELD-INGRESS")
	deleteOld := strings.Index(joined, "iptables -w -D DOCKER-USER 4")
	require.GreaterOrEqual(t, insert, 0)
	require.Greater(t, deleteOld, insert, "the protective forwarding jump must be inserted before old jumps are removed")
}

func TestLinuxHelperDisablesWireGuardWhenForwardingJumpCannotAttach(t *testing.T) {
	runner := &inputFirewallCommandRunner{
		forwardingCommandRunner: forwardingCommandRunner{value: "1"},
		failCommand:             "iptables -w -I DOCKER-USER 1 -j CYBERFIELD-INGRESS",
	}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820}

	err := helper.EnsureInterface(context.Background())
	require.ErrorContains(t, err, "attach ingress forwarding chain")
	require.Contains(t, runner.calls, "ip link set dev wg-cyberfield down")
	require.NotContains(t, runner.calls, "ip link set dev wg-cyberfield up")
}

func TestLinuxHelperRejectsApplyOutsideManagedNetworksBeforeCommands(t *testing.T) {
	tests := map[string]ApplyRequest{
		"client outside pool": {
			LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.251.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.1.0.0/24"),
		},
		"client is gateway": {
			LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.250.0.1/32"), SandboxCIDR: netip.MustParsePrefix("10.1.0.0/24"),
		},
		"client is network": {
			LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.250.0.0/32"), SandboxCIDR: netip.MustParsePrefix("10.1.0.0/24"),
		},
		"client is broadcast": {
			LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.250.0.255/32"), SandboxCIDR: netip.MustParsePrefix("10.1.0.0/24"),
		},
		"client is not host prefix": {
			LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.250.0.2/24"), SandboxCIDR: netip.MustParsePrefix("10.1.0.0/24"),
		},
		"sandbox is default route": {
			LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("0.0.0.0/0"),
		},
		"sandbox equals managed space": {
			LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.0.0.0/8"),
		},
		"sandbox outside managed space": {
			LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("192.168.1.0/24"),
		},
		"sandbox is not masked": {
			LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.1.0.1/24"),
		},
		"sandbox uses broader than allocated prefix": {
			LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.0.0.0/9"),
		},
		"sandbox overlaps Runner client pool": {
			LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.250.0.0/24"),
		},
	}

	for name, request := range tests {
		t.Run(name, func(t *testing.T) {
			runner := &recordingCommandRunner{}
			helper := &LinuxHelper{
				Runner: runner, Interface: "wg-cyberfield", GatewayAddress: "10.250.0.1/24",
				SandboxAddressSpace: "10.0.0.0/8",
			}

			_, err := helper.Apply(context.Background(), request)
			if err == nil {
				t.Fatal("expected boundary validation error")
			}
			if runner.calls != 0 {
				t.Fatalf("invalid request executed %d privileged commands", runner.calls)
			}
		})
	}
}

func TestLinuxHelperAcceptsExplicitRunnerClientPool(t *testing.T) {
	runner := &recordingCommandRunner{}
	helper := &LinuxHelper{
		Runner: runner, Interface: "wg-cyberfield", GatewayAddress: "10.250.0.1/24",
		RunnerClientPool: "10.251.0.0/24", SandboxAddressSpace: "10.0.0.0/8",
	}
	_, err := helper.Apply(context.Background(), ApplyRequest{
		LeaseID: "reserved", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.251.0.1/32"), SandboxCIDR: netip.MustParsePrefix("10.1.0.0/24"),
	})
	if err == nil || runner.calls != 0 {
		t.Fatalf("gateway-reserved first host was not rejected before commands: err=%v calls=%d", err, runner.calls)
	}

	_, err = helper.Apply(context.Background(), ApplyRequest{
		LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.251.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.1.0.0/24"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if runner.calls == 0 {
		t.Fatal("valid request did not reach privileged command runner")
	}
	joined := strings.Join(runner.log, "\n")
	if !strings.Contains(joined, "ip route replace 10.251.0.2/32 dev wg-cyberfield") {
		t.Fatalf("custom Runner route was not applied: %s", joined)
	}
	_, err = helper.Revoke(context.Background(), RevokeRequest{
		LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.251.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.1.0.0/24"),
	})
	if err != nil {
		t.Fatal(err)
	}
	joined = strings.Join(runner.log, "\n")
	if !strings.Contains(joined, "ip route del 10.251.0.2/32 dev wg-cyberfield") {
		t.Fatalf("custom Runner route was not removed: %s", joined)
	}
}

func TestLinuxHelperRejectsOverbroadRunnerPoolBeforeCommands(t *testing.T) {
	runner := &recordingCommandRunner{}
	helper := &LinuxHelper{
		Runner: runner, Interface: "wg-cyberfield", GatewayAddress: "10.250.0.1/24",
		RunnerClientPool: "10.0.0.0/15", SandboxAddressSpace: "10.0.0.0/8", SandboxPrefixBits: 24,
	}
	_, err := helper.Apply(context.Background(), ApplyRequest{
		LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.1.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.2.0.0/24"),
	})
	if err == nil || runner.calls != 0 {
		t.Fatalf("overbroad pool was not rejected before commands: err=%v calls=%d", err, runner.calls)
	}
}

func TestLinuxHelperRevokeToleratesAlreadyMissingClientRoute(t *testing.T) {
	runner := &missingRouteCommandRunner{}
	helper := &LinuxHelper{
		Runner: runner, Interface: "wg-cyberfield", GatewayAddress: "10.250.0.1/24",
		RunnerClientPool: "10.251.0.0/24", SandboxAddressSpace: "10.0.0.0/8", SandboxPrefixBits: 24,
	}
	request := ApplyRequest{
		LeaseID: "lease", ClientPublicKey: "key", ClientAddress: netip.MustParsePrefix("10.251.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.1.0.0/24"),
	}
	_, err := helper.Apply(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	_, err = helper.Revoke(context.Background(), RevokeRequest{
		LeaseID: request.LeaseID, ClientPublicKey: request.ClientPublicKey,
		ClientAddress: request.ClientAddress, SandboxCIDR: request.SandboxCIDR,
	})
	if err != nil {
		t.Fatalf("missing client route must be idempotent: %v", err)
	}
}

func TestLinuxHelperKeepsSharedSandboxCIDRUntilLastLease(t *testing.T) {
	runner := &recordingCommandRunner{}
	helper := &LinuxHelper{
		Runner: runner, Interface: "wg-cyberfield", GatewayAddress: "10.250.0.1/24",
		RunnerClientPool: "10.251.0.0/24", SandboxAddressSpace: "10.0.0.0/8", SandboxPrefixBits: 24,
	}
	first := ApplyRequest{LeaseID: "lease-a", ClientPublicKey: "key-a", ClientAddress: netip.MustParsePrefix("10.251.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.1.0.0/24")}
	second := ApplyRequest{LeaseID: "lease-b", ClientPublicKey: "key-b", ClientAddress: netip.MustParsePrefix("10.251.0.3/32"), SandboxCIDR: first.SandboxCIDR}
	require.NoError(t, func() error { _, err := helper.Apply(context.Background(), first); return err }())
	require.NoError(t, func() error { _, err := helper.Apply(context.Background(), second); return err }())

	start := len(runner.log)
	_, err := helper.Revoke(context.Background(), RevokeRequest{LeaseID: first.LeaseID, ClientPublicKey: first.ClientPublicKey, ClientAddress: first.ClientAddress, SandboxCIDR: first.SandboxCIDR})
	require.NoError(t, err)
	require.NotContains(t, strings.Join(runner.log[start:], "\n"), "nft delete element inet cyberfield sandbox_cidrs")

	start = len(runner.log)
	_, err = helper.Revoke(context.Background(), RevokeRequest{LeaseID: second.LeaseID, ClientPublicKey: second.ClientPublicKey, ClientAddress: second.ClientAddress, SandboxCIDR: second.SandboxCIDR})
	require.NoError(t, err)
	require.Contains(t, strings.Join(runner.log[start:], "\n"), "nft delete element inet cyberfield sandbox_cidrs")
}

func TestNftElementMissingRecognizesNftablesDiagnostics(t *testing.T) {
	require.True(t, nftElementMissing([]byte("Error: element does not exist")))
	require.True(t, nftElementMissing([]byte("No such element")))
	require.False(t, nftElementMissing([]byte("permission denied")))
}

func (r readinessCommandRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	command := name + " " + strings.Join(args, " ")
	return r.outputs[command], r.errors[command]
}

func TestLinuxHelperReadinessInspectsLiveGateway(t *testing.T) {
	privateKey := make([]byte, 32)
	for i := range privateKey {
		privateKey[i] = byte(i + 1)
	}
	key, err := ecdh.X25519().NewPrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	publicKey := key.PublicKey().Bytes()
	privateKeyFile := writePrivateKey(t, privateKey)
	wantPublicKey := base64.StdEncoding.EncodeToString(publicKey)
	runner := readinessCommandRunner{outputs: map[string][]byte{
		"wg show wg-cyberfield":                                      []byte("interface: wg-cyberfield\n"),
		"ip -o link show dev wg-cyberfield":                          []byte("7: wg-cyberfield: <POINTOPOINT,NOARP,UP,LOWER_UP> mtu 1420 state UNKNOWN mode DEFAULT\n"),
		"ip -4 -o address show dev wg-cyberfield":                    []byte("7: wg-cyberfield inet 10.250.0.1/24 scope global wg-cyberfield\n"),
		"wg show wg-cyberfield public-key":                           []byte(wantPublicKey + "\n"),
		"wg show wg-cyberfield listen-port":                          []byte("51820\n"),
		"sysctl -n net.ipv4.ip_forward":                              []byte("1\n"),
		"iptables -w -S INPUT":                                       []byte("-P INPUT ACCEPT\n-A INPUT -j CYBERFIELD-INGRESS-INPUT\n"),
		"iptables -w -S CYBERFIELD-INGRESS-INPUT":                    []byte("-N CYBERFIELD-INGRESS-INPUT\n-A CYBERFIELD-INGRESS-INPUT -i wg-cyberfield -j DROP\n"),
		"iptables -w -S DOCKER-USER":                                 []byte("-N DOCKER-USER\n-A DOCKER-USER -j CYBERFIELD-INGRESS\n-A DOCKER-USER -j RETURN\n"),
		"iptables -w -C CYBERFIELD-INGRESS -i wg-cyberfield -j DROP": nil,
		"nft list set inet cyberfield sandbox_cidrs":                 []byte("table inet cyberfield { set sandbox_cidrs {} }\n"),
	}}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", GatewayAddress: "10.250.0.1/24", PrivateKeyFile: privateKeyFile, ListenPort: 51820}

	health, err := helper.Readiness(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !health.Ready || health.Interface != "wg-cyberfield" || health.PublicKey != wantPublicKey || health.ListenPort != 51820 {
		t.Fatalf("unexpected health: %+v", health)
	}
}

func TestLinuxHelperReadinessRejectsUnexpectedHostInputRules(t *testing.T) {
	privateKey := make([]byte, 32)
	for i := range privateKey {
		privateKey[i] = byte(i + 1)
	}
	key, err := ecdh.X25519().NewPrivateKey(privateKey)
	require.NoError(t, err)
	privateKeyFile := writePrivateKey(t, privateKey)
	wantPublicKey := base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
	runner := readinessCommandRunner{outputs: map[string][]byte{
		"wg show wg-cyberfield":                                      []byte("interface: wg-cyberfield\n"),
		"ip -o link show dev wg-cyberfield":                          []byte("7: wg-cyberfield: <POINTOPOINT,NOARP,UP,LOWER_UP> mtu 1420 state UNKNOWN mode DEFAULT\n"),
		"ip -4 -o address show dev wg-cyberfield":                    []byte("7: wg-cyberfield inet 10.250.0.1/24 scope global wg-cyberfield\n"),
		"wg show wg-cyberfield public-key":                           []byte(wantPublicKey + "\n"),
		"wg show wg-cyberfield listen-port":                          []byte("51820\n"),
		"sysctl -n net.ipv4.ip_forward":                              []byte("1\n"),
		"iptables -w -S INPUT":                                       []byte("-P INPUT ACCEPT\n-A INPUT -j CYBERFIELD-INGRESS-INPUT\n"),
		"iptables -w -S CYBERFIELD-INGRESS-INPUT":                    []byte("-N CYBERFIELD-INGRESS-INPUT\n-A CYBERFIELD-INGRESS-INPUT -p tcp --dport 22 -j ACCEPT\n-A CYBERFIELD-INGRESS-INPUT -i wg-cyberfield -j DROP\n"),
		"iptables -w -C CYBERFIELD-INGRESS -i wg-cyberfield -j DROP": nil,
		"nft list set inet cyberfield sandbox_cidrs":                 []byte("table inet cyberfield { set sandbox_cidrs {} }\n"),
	}}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", GatewayAddress: "10.250.0.1/24", PrivateKeyFile: privateKeyFile, ListenPort: 51820}

	health, err := helper.Readiness(context.Background())
	require.ErrorContains(t, err, "host input")
	require.False(t, health.Ready)
}

func TestLinuxHelperReadinessRejectsMisorderedOrDuplicateForwardingJumps(t *testing.T) {
	privateKey := make([]byte, 32)
	for i := range privateKey {
		privateKey[i] = byte(i + 1)
	}
	key, err := ecdh.X25519().NewPrivateKey(privateKey)
	require.NoError(t, err)
	privateKeyFile := writePrivateKey(t, privateKey)
	wantPublicKey := base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
	runner := readinessCommandRunner{outputs: map[string][]byte{
		"wg show wg-cyberfield":                                      []byte("interface: wg-cyberfield\n"),
		"ip -o link show dev wg-cyberfield":                          []byte("7: wg-cyberfield: <POINTOPOINT,NOARP,UP,LOWER_UP> mtu 1420 state UNKNOWN mode DEFAULT\n"),
		"ip -4 -o address show dev wg-cyberfield":                    []byte("7: wg-cyberfield inet 10.250.0.1/24 scope global wg-cyberfield\n"),
		"wg show wg-cyberfield public-key":                           []byte(wantPublicKey + "\n"),
		"wg show wg-cyberfield listen-port":                          []byte("51820\n"),
		"sysctl -n net.ipv4.ip_forward":                              []byte("1\n"),
		"iptables -w -S INPUT":                                       []byte("-P INPUT ACCEPT\n-A INPUT -j CYBERFIELD-INGRESS-INPUT\n"),
		"iptables -w -S CYBERFIELD-INGRESS-INPUT":                    []byte("-N CYBERFIELD-INGRESS-INPUT\n-A CYBERFIELD-INGRESS-INPUT -i wg-cyberfield -j DROP\n"),
		"iptables -w -S DOCKER-USER":                                 []byte("-N DOCKER-USER\n-A DOCKER-USER -j ACCEPT\n-A DOCKER-USER -j CYBERFIELD-INGRESS\n-A DOCKER-USER -j CYBERFIELD-INGRESS\n"),
		"iptables -w -C CYBERFIELD-INGRESS -i wg-cyberfield -j DROP": nil,
		"nft list set inet cyberfield sandbox_cidrs":                 []byte("table inet cyberfield { set sandbox_cidrs {} }\n"),
	}}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", GatewayAddress: "10.250.0.1/24", PrivateKeyFile: privateKeyFile, ListenPort: 51820}

	health, err := helper.Readiness(context.Background())
	require.ErrorContains(t, err, "forwarding chain")
	require.False(t, health.Ready)
}

func TestLinuxHelperReadinessRejectsMissingHostInputDefaultDeny(t *testing.T) {
	privateKey := make([]byte, 32)
	for i := range privateKey {
		privateKey[i] = byte(i + 1)
	}
	key, err := ecdh.X25519().NewPrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	privateKeyFile := writePrivateKey(t, privateKey)
	wantPublicKey := base64.StdEncoding.EncodeToString(key.PublicKey().Bytes())
	runner := readinessCommandRunner{
		outputs: map[string][]byte{
			"wg show wg-cyberfield":                                      []byte("interface: wg-cyberfield\n"),
			"ip -o link show dev wg-cyberfield":                          []byte("7: wg-cyberfield: <POINTOPOINT,NOARP,UP,LOWER_UP> mtu 1420 state UNKNOWN mode DEFAULT\n"),
			"ip -4 -o address show dev wg-cyberfield":                    []byte("7: wg-cyberfield inet 10.250.0.1/24 scope global wg-cyberfield\n"),
			"wg show wg-cyberfield public-key":                           []byte(wantPublicKey + "\n"),
			"wg show wg-cyberfield listen-port":                          []byte("51820\n"),
			"sysctl -n net.ipv4.ip_forward":                              []byte("1\n"),
			"iptables -w -S INPUT":                                       []byte("-P INPUT ACCEPT\n-A INPUT -j CYBERFIELD-INGRESS-INPUT\n"),
			"iptables -w -S CYBERFIELD-INGRESS-INPUT":                    []byte("-N CYBERFIELD-INGRESS-INPUT\n"),
			"iptables -w -C CYBERFIELD-INGRESS -i wg-cyberfield -j DROP": nil,
		},
	}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", GatewayAddress: "10.250.0.1/24", PrivateKeyFile: privateKeyFile, ListenPort: 51820}

	_, err = helper.Readiness(context.Background())
	if err == nil || !strings.Contains(err.Error(), "host input default deny") {
		t.Fatalf("expected missing host input default deny error, got %v", err)
	}
}

func TestLinuxHelperReadinessRejectsDownInterface(t *testing.T) {
	privateKey := make([]byte, 32)
	privateKey[0] = 1
	privateKeyFile := writePrivateKey(t, privateKey)
	runner := readinessCommandRunner{outputs: map[string][]byte{
		"wg show wg-cyberfield":             []byte("interface: wg-cyberfield\n"),
		"ip -o link show dev wg-cyberfield": []byte("7: wg-cyberfield: <POINTOPOINT,NOARP> mtu 1420 state DOWN mode DEFAULT\n"),
	}}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", GatewayAddress: "10.250.0.1/24", PrivateKeyFile: privateKeyFile, ListenPort: 51820}

	_, err := helper.Readiness(context.Background())
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "down") {
		t.Fatalf("expected down interface error, got %v", err)
	}
}

func TestLinuxHelperReadinessRejectsConfiguredKeyMismatch(t *testing.T) {
	privateKey := make([]byte, 32)
	privateKey[0] = 1
	privateKeyFile := writePrivateKey(t, privateKey)
	runner := readinessCommandRunner{outputs: map[string][]byte{
		"wg show wg-cyberfield":                   []byte("interface: wg-cyberfield\n"),
		"ip -o link show dev wg-cyberfield":       []byte("7: wg-cyberfield: <POINTOPOINT,NOARP,UP,LOWER_UP> mtu 1420 state UNKNOWN mode DEFAULT\n"),
		"ip -4 -o address show dev wg-cyberfield": []byte("7: wg-cyberfield inet 10.250.0.1/24 scope global wg-cyberfield\n"),
		"wg show wg-cyberfield public-key":        []byte("wrong-key\n"),
	}}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", GatewayAddress: "10.250.0.1/24", PrivateKeyFile: privateKeyFile, ListenPort: 51820}

	_, err := helper.Readiness(context.Background())
	if err == nil || !strings.Contains(err.Error(), "public key") {
		t.Fatalf("expected public key mismatch, got %v", err)
	}
}

func TestLinuxHelperReadinessPreservesInspectionFailure(t *testing.T) {
	privateKey := make([]byte, 32)
	privateKey[0] = 1
	privateKeyFile := writePrivateKey(t, privateKey)
	runner := readinessCommandRunner{
		outputs: map[string][]byte{"wg show wg-cyberfield": []byte("Operation not permitted")},
		errors:  map[string]error{"wg show wg-cyberfield": errors.New("exit status 1")},
	}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield", GatewayAddress: "10.250.0.1/24", PrivateKeyFile: privateKeyFile, ListenPort: 51820}

	_, err := helper.Readiness(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Operation not permitted") {
		t.Fatalf("expected command diagnostics, got %v", err)
	}
}

func TestLinuxHelperObserveIsLeaseScoped(t *testing.T) {
	runner := &commandFake{}
	helper := &LinuxHelper{Runner: runner, Interface: "wg-cyberfield"}
	op, err := helper.Observe(context.Background(), "unknown-lease")
	if err != nil || op.PeerPresent || op.RulesPresent {
		t.Fatalf("unknown lease must not observe another peer: %+v %v", op, err)
	}
}

func writePrivateKey(t *testing.T, privateKey []byte) string {
	t.Helper()
	path := t.TempDir() + "/gateway.key"
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(privateKey)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

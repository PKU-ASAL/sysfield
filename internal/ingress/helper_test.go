package ingress

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"testing"
)

func TestFakeHelperApplyAndRevoke(t *testing.T) {
	h := NewFakeHelper()
	op, err := h.Apply(context.Background(), ApplyRequest{LeaseID: "l1", SandboxID: "s1", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.122.7.0/24")})
	if err != nil || !op.PeerPresent || !op.RulesPresent {
		t.Fatalf("apply: %+v %v", op, err)
	}
	gone, err := h.Revoke(context.Background(), RevokeRequest{LeaseID: op.ID})
	if err != nil || gone.PeerPresent || gone.RulesPresent {
		t.Fatalf("revoke: %+v %v", gone, err)
	}
}

type failingCommandRunner struct{}

func (failingCommandRunner) Run(context.Context, string, ...string) ([]byte, error) {
	return []byte("RTNETLINK answers: Operation not permitted"), errors.New("exit status 2")
}

func TestLinuxHelperPreservesCommandDiagnostics(t *testing.T) {
	h := &LinuxHelper{Runner: failingCommandRunner{}, Interface: "wg-cyberfield"}
	_, err := h.Apply(context.Background(), ApplyRequest{LeaseID: "lease", ClientPublicKey: "pub", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.122.7.0/24")})
	if err == nil || !strings.Contains(err.Error(), "Operation not permitted") {
		t.Fatalf("error must retain command stderr, got %v", err)
	}
}

type commandFake struct{ calls []string }

func (f *commandFake) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	return []byte("peer-key"), nil
}

func TestLinuxHelperUsesWireguardAndNftables(t *testing.T) {
	f := &commandFake{}
	h := &LinuxHelper{Runner: f, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820}
	_, err := h.Apply(context.Background(), ApplyRequest{LeaseID: "lease", ClientPublicKey: "pub", ClientAddress: netip.MustParsePrefix("10.250.0.2/32"), SandboxCIDR: netip.MustParsePrefix("10.122.7.0/24")})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 5 || !strings.HasPrefix(f.calls[0], "wg ") || !strings.HasPrefix(f.calls[1], "ip route replace ") || !strings.HasPrefix(f.calls[2], "nft ") {
		t.Fatalf("calls=%v", f.calls)
	}
	if !strings.Contains(f.calls[0], "allowed-ips 10.250.0.2/32") || strings.Contains(f.calls[0], "/32/32") {
		t.Fatalf("invalid WireGuard allowed IP: %s", f.calls[0])
	}
	for _, call := range f.calls[3:] {
		if !strings.Contains(call, "iptables -w -C CYBERFIELD-INGRESS") {
			t.Fatalf("reconciliation must check exact rule before insertion: %v", f.calls)
		}
	}
}

func TestLinuxHelperInitializesForwardingAndFirewall(t *testing.T) {
	f := &commandFake{}
	h := &LinuxHelper{Runner: f, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820}
	if err := h.EnsureInterface(context.Background()); err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(f.calls, "\n")
	for _, want := range []string{"ip link set dev wg-cyberfield up", "sysctl -w net.ipv4.ip_forward=1", "nft add table inet cyberfield", "nft add set inet cyberfield sandbox_cidrs"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %s", want, joined)
		}
	}
}

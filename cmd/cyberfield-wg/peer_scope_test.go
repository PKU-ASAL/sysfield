package main

import (
	"errors"
	"io"
	"net/netip"
	"strings"
	"testing"
)

type scopeTestDevice struct {
	calls     []string
	failFirst bool
	closed    bool
}

func (d *scopeTestDevice) IpcSetOperation(r io.Reader) error {
	b, _ := io.ReadAll(r)
	d.calls = append(d.calls, string(b))
	if d.failFirst && len(d.calls) == 1 {
		return errors.New("device failure")
	}
	return nil
}
func (d *scopeTestDevice) Up() error { return nil }
func (d *scopeTestDevice) Close()    { d.closed = true }

func testScope() *peerScope {
	return &peerScope{peers: map[string]scopedPeer{}, vmPools: []netip.Prefix{netip.MustParsePrefix("10.240.0.0/12")}, localIPs: func() ([]netip.Addr, error) { return nil, nil }, restore: func(string) error { return nil }}
}
func scopeRequest() registerPeerRequest {
	return registerPeerRequest{TunnelIP: "100.64.0.7", AllowedIPs: []string{"100.64.0.7/32"}, DestinationCIDRs: []string{"10.240.0.0/24"}}
}

func TestPeerScopeDefaultDisabled(t *testing.T) {
	t.Setenv("CYBERFIELD_WG_PEER_SCOPE", "")
	t.Setenv("CYBERFIELD_WG_VM_CIDRS", "bad value is ignored while off")
	p, err := loadPeerScope()
	if err != nil || p != nil {
		t.Fatal(p, err)
	}
	t.Setenv("CYBERFIELD_WG_PEER_SCOPE", "false")
	p, err = loadPeerScope()
	if err != nil || p != nil {
		t.Fatal(p, err)
	}
	t.Setenv("CYBERFIELD_WG_PEER_SCOPE", "typo")
	if _, err = loadPeerScope(); err == nil {
		t.Fatal("invalid flag accepted")
	}
}

func TestPeerScopeAllowsOneAllocatedSubnetInsideSharedEnvironmentPool(t *testing.T) {
	t.Setenv("CYBERFIELD_WG_PEER_SCOPE", "true")
	t.Setenv("CYBERFIELD_WG_VM_CIDRS", "10.204.0.0/24")
	p, err := loadPeerScope()
	if err != nil || p == nil || !p.isVM(netip.MustParsePrefix("10.204.0.0/24")) {
		t.Fatal(p, err)
	}
	p.localIPs = func() ([]netip.Addr, error) { return nil, nil }
	req := scopeRequest()
	req.DestinationCIDRs = []string{"10.204.0.0/24"}
	if _, err := p.validate(req); err != nil {
		t.Fatal(err)
	}
}

func TestVMScopedRoutingKeepsDockerDefaultsAndOmitsBroadPoolRules(t *testing.T) {
	broadInput := []string{"-s", environmentCIDR, "-m", "conntrack", "!", "--ctstate", "ESTABLISHED,RELATED", "-j", "DROP"}
	broadForward := []string{"-s", environmentCIDR, "-d", managementCIDR, "-j", "DROP"}
	if !hasRule(inputIsolationRulesForScope(false), broadInput) ||
		!hasRule(forwardIsolationRulesForScope(false), broadForward) {
		t.Fatal("Docker default isolation rules changed")
	}
	if hasRule(inputIsolationRulesForScope(true), broadInput) ||
		hasRule(forwardIsolationRulesForScope(true), broadForward) {
		t.Fatal("VM scope installed a broad shared-pool firewall rule")
	}
	overlayGuard := []string{"-i", tunName, "-s", overlayCIDR, "-d", managementCIDR, "-j", "DROP"}
	if !hasRule(inputIsolationRulesForScope(true), overlayGuard) ||
		!hasRule(forwardIsolationRulesForScope(true), overlayGuard) {
		t.Fatal("VM scope lost contestant management-network protection")
	}
	owned := ownedRoutingRulesForScope(39921, true)
	if hasOwnedRule(owned, "filter", "INPUT", []string{"-p", "udp", "--dport", "39921", "-j", "ACCEPT"}) {
		t.Fatal("VM WireGuard port is exposed to every source")
	}
	if !hasOwnedRule(owned, "filter", "INPUT", []string{"-s", "169.254.240.2/32", "-d", "169.254.240.1/32", "-p", "udp", "--dport", "39921", "-j", "ACCEPT"}) {
		t.Fatal("VM WireGuard listener is not restricted to the E2E veth")
	}
	if !hasOwnedRule(owned, "mangle", "FORWARD", vmE2ENATMarkRule()) {
		t.Fatal("VM traffic marking is not limited to the candidate tunnel")
	}
	if !hasOwnedRule(owned, "nat", "POSTROUTING", []string{"-m", "mark", "--mark", vmE2ENATMark, "-j", "MASQUERADE"}) {
		t.Fatal("VM NAT rule is not limited to marked candidate traffic")
	}
}

func hasRule(rules [][]string, want []string) bool {
	for _, rule := range rules {
		if strings.Join(rule, " ") == strings.Join(want, " ") {
			return true
		}
	}
	return false
}

func hasOwnedRule(rules []iptablesRule, table, chain string, want []string) bool {
	for _, rule := range rules {
		if rule.table == table && rule.chain == chain && strings.Join(rule.args, " ") == strings.Join(want, " ") {
			return true
		}
	}
	return false
}

func TestPeerScopeRejectsReservedPools(t *testing.T) {
	t.Setenv("CYBERFIELD_WG_PEER_SCOPE", "true")
	for _, raw := range []string{"0.0.0.0/0", "::/0", "10.204.0.0/14", "172.16.0.0/12", "10.240.1.0/12"} {
		t.Setenv("CYBERFIELD_WG_VM_CIDRS", raw)
		if _, err := loadPeerScope(); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestPeerScopeValidatesSourceAndDestination(t *testing.T) {
	p := testScope()
	if _, err := p.validate(scopeRequest()); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"0.0.0.0/0", "172.16.0.0/24", "10.240.0.1/24", "10.204.0.0/16", "10.200.0.0/24", "::/128"} {
		r := scopeRequest()
		r.DestinationCIDRs = []string{raw}
		if _, err := p.validate(r); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	r := scopeRequest()
	r.AllowedIPs = []string{"100.64.0.0/24"}
	if _, err := p.validate(r); err == nil {
		t.Fatal("broad source accepted")
	}
	r = scopeRequest()
	r.DestinationCIDRs = nil
	if _, err := p.validate(r); err == nil {
		t.Fatal("missing authorization accepted")
	}
	p.localIPs = func() ([]netip.Addr, error) { return []netip.Addr{netip.MustParseAddr("100.64.0.7")}, nil }
	if _, err := p.validate(scopeRequest()); err == nil {
		t.Fatal("host address collision accepted")
	}
}

func TestPeerScopeAtomicGrantRevokeAndCollision(t *testing.T) {
	p := testScope()
	var scripts []string
	p.restore = func(s string) error { scripts = append(scripts, s); return nil }
	d := &scopeTestDevice{}
	if err := p.register(scopeRequest(), "key-a", d); err != nil {
		t.Fatal(err)
	}
	if err := p.register(scopeRequest(), "key-b", d); err == nil {
		t.Fatal("duplicate source stole peer")
	}
	if len(d.calls) != 1 {
		t.Fatal("collision reached device")
	}
	if !strings.Contains(scripts[0], "-s 100.64.0.7/32 -d 10.240.0.0/24 -j ACCEPT") || !strings.Contains(scripts[0], "-A "+scopeChain+" -j DROP") {
		t.Fatal(scripts)
	}
	if err := p.remove("key-a", d); err != nil {
		t.Fatal(err)
	}
	last := scripts[len(scripts)-1]
	if strings.Contains(last, "-s 100.64.0.7/32") {
		t.Fatal("revoked peer remains allowed")
	}
	if !strings.Contains(last, "-A "+vmHostChain+" -s 10.240.0.0/24") {
		t.Fatal("revocation removed live VM protection")
	}
	if strings.Contains(last, "-s 10.240.0.0/12") {
		t.Fatal("guard affects unowned subnets")
	}
	if err := p.remove("key-a", d); err != nil {
		t.Fatal("remove not idempotent", err)
	}
	if err := p.register(scopeRequest(), "key-b", d); err != nil {
		t.Fatal("regrant after revocation failed", err)
	}
}

func TestPeerScopeFailuresDoNotCommitGrant(t *testing.T) {
	p := testScope()
	d := &scopeTestDevice{}
	p.restore = func(string) error { return errors.New("transaction failed") }
	if err := p.register(scopeRequest(), "key", d); err == nil {
		t.Fatal("failure accepted")
	}
	if len(d.calls) != 0 || len(p.peers) != 0 {
		t.Fatal("firewall failure reached device")
	}
	p.restore = func(string) error { return nil }
	d.failFirst = true
	if err := p.register(scopeRequest(), "key", d); err == nil {
		t.Fatal("device failure accepted")
	}
	if len(p.peers) != 0 || len(d.calls) != 2 || !strings.Contains(d.calls[1], "remove=true") {
		t.Fatal("device failure not undone", d.calls)
	}
	p = testScope()
	n := 0
	p.restore = func(string) error {
		n++
		if n > 1 {
			return errors.New("rollback failed")
		}
		return nil
	}
	d = &scopeTestDevice{failFirst: true}
	if err := p.register(scopeRequest(), "key", d); err == nil || !d.closed {
		t.Fatal("rollback failure not fail closed")
	}
}

func TestVMScopedRulesUseConfiguredTunnelName(t *testing.T) {
	previous := tunName
	tunName = "wg-lab01"
	defer func() { tunName = previous }()

	attached := scopeAttachments()
	if len(attached[0]) < 3 || attached[0][1] != "-i" || attached[0][2] != "wg-lab01" {
		t.Fatalf("peer-scope attachment did not use configured interface: %v", attached[0])
	}
	if !hasOwnedRule(ownedRoutingRulesForScope(39921, true), "mangle", "FORWARD", []string{"-i", "wg-lab01", "-s", overlayCIDR, "-j", "MARK", "--set-xmark", vmE2ENATMark}) {
		t.Fatal("VM NAT mark rule did not use configured interface")
	}
}

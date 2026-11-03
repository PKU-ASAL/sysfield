package main

import (
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
)

const scopeChain = "CFWG-PEER-SCOPE"
const vmHostChain = "CFWG-VM-HOST"
const vmForwardChain = "CFWG-VM-FWD"

type scopedPeer struct {
	tunnel       string
	destinations []string
}
type peerScope struct {
	mu          sync.Mutex
	peers       map[string]scopedPeer
	protectedVM map[string]bool
	vmPools     []netip.Prefix
	command     func(...string) error
	restore     func(string) error
	localIPs    func() ([]netip.Addr, error)
}

func loadPeerScope() (*peerScope, error) {
	value := os.Getenv("CYBERFIELD_WG_PEER_SCOPE")
	if value == "" {
		return nil, nil
	}
	enabled, err := strconv.ParseBool(value)
	if err != nil {
		return nil, fmt.Errorf("CYBERFIELD_WG_PEER_SCOPE: %w", err)
	}
	if !enabled {
		return nil, nil
	}
	p := &peerScope{peers: map[string]scopedPeer{}, protectedVM: map[string]bool{}, command: scopeCommand, restore: scopeRestore, localIPs: hostIPv4}
	for _, raw := range strings.Split(os.Getenv("CYBERFIELD_WG_VM_CIDRS"), ",") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil || !prefix.Addr().Is4() || !prefix.Addr().IsPrivate() || prefix != prefix.Masked() || prefix.Bits() < 12 || prefix.Bits() > 24 {
			return nil, fmt.Errorf("CYBERFIELD_WG_VM_CIDRS: invalid dedicated IPv4 pool %q", raw)
		}
		for _, reserved := range []string{overlayCIDR, managementCIDR} {
			if prefix.Overlaps(netip.MustParsePrefix(reserved)) {
				return nil, fmt.Errorf("VM pool overlaps reserved range %s", reserved)
			}
		}
		environment := netip.MustParsePrefix(environmentCIDR)
		if environment.Overlaps(prefix) && (prefix.Bits() != 24 || !environment.Contains(prefix.Addr())) {
			return nil, fmt.Errorf("VM pool overlapping the shared environment range must be a single /24: %s", prefix)
		}
		p.vmPools = append(p.vmPools, prefix)
	}
	return p, nil
}

func scopeCommand(args ...string) error {
	out, err := exec.Command("iptables", append([]string{"-w", "5"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("peer scope iptables: %w: %s", err, out)
	}
	return nil
}

func scopeRestore(script string) error {
	cmd := exec.Command("iptables-restore", "--wait", "5", "--noflush")
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("peer scope transaction: %w: %s", err, out)
	}
	return nil
}

func hostIPv4() ([]netip.Addr, error) {
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	var result []netip.Addr
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err == nil && prefix.Addr().Is4() {
			result = append(result, prefix.Addr())
		}
	}
	return result, nil
}

// Rules only match this process's TUN or the VM subnets actually registered.
// Do not install a broad 10.240/12 rule: other host workloads may use part of it.
func scopeAttachments() [][]string {
	return [][]string{
		{"FORWARD", "-i", tunName, "-m", "comment", "--comment", "cyberfield-peer-scope", "-j", scopeChain},
		{"INPUT", "-i", tunName, "-m", "comment", "--comment", "cyberfield-peer-scope-host", "-j", "DROP"},
		{"INPUT", "-m", "comment", "--comment", "cyberfield-vm-host", "-j", vmHostChain},
		{"FORWARD", "-m", "comment", "--comment", "cyberfield-vm-management", "-j", vmForwardChain},
	}
}

func (p *peerScope) start() error {
	// This singleton owns the configured TUN and shared host firewall chains.
	// Keep one service per host; stale owned rules are removed on restart.
	p.stop()
	if err := p.restore(p.render(nil)); err != nil {
		return err
	}
	for _, rule := range scopeAttachments() {
		args := append([]string{"-I", rule[0], "1"}, rule[1:]...)
		if err := p.command(args...); err != nil {
			p.stop()
			return err
		}
	}
	return nil
}

func (p *peerScope) stop() {
	for _, rule := range scopeAttachments() {
		for p.command(append([]string{"-D"}, rule...)...) == nil {
		}
	}
	for _, chain := range []string{scopeChain, vmHostChain, vmForwardChain} {
		_ = p.command("-F", chain)
		_ = p.command("-X", chain)
	}
}

func (p *peerScope) isVM(prefix netip.Prefix) bool {
	for _, pool := range p.vmPools {
		if pool.Bits() <= prefix.Bits() && pool.Contains(prefix.Addr()) {
			return true
		}
	}
	return false
}

func (p *peerScope) validate(req registerPeerRequest) (scopedPeer, error) {
	address, err := netip.ParseAddr(req.TunnelIP)
	overlay := netip.MustParsePrefix(overlayCIDR)
	if err != nil || !address.Is4() || !overlay.Contains(address) || address == overlay.Addr() || address == netip.MustParseAddr("100.64.0.1") || address == netip.MustParseAddr("100.64.0.255") {
		return scopedPeer{}, fmt.Errorf("peer scope: tunnel_ip must be a usable contestant overlay address")
	}
	if len(req.AllowedIPs) != 1 || req.AllowedIPs[0] != address.String()+"/32" {
		return scopedPeer{}, fmt.Errorf("peer scope: allowed_ips must contain exactly tunnel_ip/32")
	}
	locals, err := p.localIPs()
	if err != nil {
		return scopedPeer{}, fmt.Errorf("peer scope: inspect local addresses: %w", err)
	}
	for _, local := range locals {
		if local == address {
			return scopedPeer{}, fmt.Errorf("peer scope: tunnel address conflicts with an existing host address")
		}
	}
	if len(req.DestinationCIDRs) == 0 || len(req.DestinationCIDRs) > 32 {
		return scopedPeer{}, fmt.Errorf("peer scope: 1..32 destination_cidrs required")
	}
	seen := map[string]bool{}
	result := scopedPeer{tunnel: address.String()}
	for _, raw := range req.DestinationCIDRs {
		prefix, err := netip.ParsePrefix(raw)
		if err != nil || !prefix.Addr().Is4() || prefix != prefix.Masked() || prefix.Bits() < 24 {
			return scopedPeer{}, fmt.Errorf("peer scope: destination must be a canonical IPv4 /24 or narrower")
		}
		docker := netip.MustParsePrefix(environmentCIDR)
		if !(docker.Contains(prefix.Addr()) && docker.Bits() <= prefix.Bits()) && !p.isVM(prefix) {
			return scopedPeer{}, fmt.Errorf("peer scope: destination is outside configured environment pools")
		}
		if !seen[raw] {
			result.destinations = append(result.destinations, raw)
			seen[raw] = true
		}
	}
	sort.Strings(result.destinations)
	return result, nil
}

func copyScopedPeers(source map[string]scopedPeer) map[string]scopedPeer {
	result := make(map[string]scopedPeer, len(source))
	for key, value := range source {
		result[key] = value
	}
	return result
}

func (p *peerScope) register(req registerPeerRequest, key string, device wgDevice) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	value, err := p.validate(req)
	if err != nil {
		return err
	}
	for oldKey, old := range p.peers {
		if oldKey != key && old.tunnel == value.tunnel {
			return fmt.Errorf("peer scope: tunnel address already belongs to another active peer; revoke it before regrant")
		}
	}
	next := copyScopedPeers(p.peers)
	next[key] = value
	if err := p.restore(p.render(next)); err != nil {
		return err
	}
	if p.protectedVM == nil {
		p.protectedVM = map[string]bool{}
	}
	for _, destination := range value.destinations {
		if p.isVM(netip.MustParsePrefix(destination)) {
			p.protectedVM[destination] = true
		}
	}
	if err := device.IpcSetOperation(strings.NewReader(peerConfig(key, req.AllowedIPs))); err != nil {
		// A partially applied UAPI operation cannot retain a broader permission.
		if removeErr := device.IpcSetOperation(strings.NewReader(removePeerConfig(key))); removeErr != nil {
			device.Close()
		}
		delete(p.peers, key)
		if restoreErr := p.restore(p.render(p.peers)); restoreErr != nil {
			device.Close() // fail closed if both configuration and rollback fail
			return fmt.Errorf("peer scope: register failed (%v); rollback failed: %w", err, restoreErr)
		}
		return fmt.Errorf("peer scope: configure peer: %w", err)
	}
	p.peers = next
	return nil
}

func (p *peerScope) remove(key string, device wgDevice) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	next := copyScopedPeers(p.peers)
	delete(next, key)
	// Deny before deleting the cryptographic identity, including existing flows.
	if err := p.restore(p.render(next)); err != nil {
		return err
	}
	p.peers = next
	return device.IpcSetOperation(strings.NewReader(removePeerConfig(key)))
}

func (p *peerScope) render(peers map[string]scopedPeer) string {
	var out strings.Builder
	out.WriteString("*filter\n")
	for _, chain := range []string{scopeChain, vmHostChain, vmForwardChain} {
		fmt.Fprintf(&out, ":%s - [0:0]\n-F %s\n", chain, chain)
	}
	keys := make([]string, 0, len(peers))
	for key := range peers {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	vmSubnets := map[string]bool{}
	for subnet := range p.protectedVM {
		vmSubnets[subnet] = true
	}
	for _, key := range keys {
		peer := peers[key]
		for _, destination := range peer.destinations {
			fmt.Fprintf(&out, "-A %s -s %s/32 -d %s -j ACCEPT\n", scopeChain, peer.tunnel, destination)
			if p.isVM(netip.MustParsePrefix(destination)) {
				vmSubnets[destination] = true
			}
		}
	}
	out.WriteString("-A " + scopeChain + " -j DROP\n")
	var subnets []string
	for subnet := range vmSubnets {
		subnets = append(subnets, subnet)
	}
	sort.Strings(subnets)
	for _, subnet := range subnets {
		fmt.Fprintf(&out, "-A %s -s %s -m conntrack --ctstate NEW,INVALID,UNTRACKED -j DROP\n", vmHostChain, subnet)
		fmt.Fprintf(&out, "-A %s -s %s -d %s -j DROP\n", vmForwardChain, subnet, managementCIDR)
	}
	out.WriteString("-A " + vmHostChain + " -j RETURN\n-A " + vmForwardChain + " -j RETURN\nCOMMIT\n")
	return out.String()
}

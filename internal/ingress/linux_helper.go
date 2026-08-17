package ingress

import (
	"context"
	"crypto/ecdh"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

type CommandRunner interface {
	Run(context.Context, string, ...string) ([]byte, error)
}
type OSCommandRunner struct{}

func (OSCommandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return newOSCommand(ctx, name, args...).CombinedOutput()
}

const linuxCapabilityNetAdmin = uintptr(12)

func newOSCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	command := exec.CommandContext(ctx, name, args...)
	command.SysProcAttr = &syscall.SysProcAttr{AmbientCaps: []uintptr{linuxCapabilityNetAdmin}}
	return command
}

type LinuxHelper struct {
	Runner                      CommandRunner
	Interface, GatewayPublicKey string
	GatewayAddress              string
	RunnerClientPool            string
	SandboxAddressSpace         string
	SandboxPrefixBits           int
	PrivateKeyFile              string
	OwnershipStateFile          string
	ListenPort                  int
	mutationMu                  sync.Mutex
	mu                          sync.Mutex
	peers                       map[string]string
	cidrs                       map[string]string
	clients                     map[string]string
	peerOwners                  map[string]string
	clientOwners                map[string]string
	ownershipLoaded             bool
}

type ownershipState struct {
	Version      int               `json:"version"`
	Peers        map[string]string `json:"peers"`
	CIDRs        map[string]string `json:"cidrs"`
	Clients      map[string]string `json:"clients"`
	PeerOwners   map[string]string `json:"peer_owners"`
	ClientOwners map[string]string `json:"client_owners"`
}

func (h *LinuxHelper) LoadOwnershipState() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.initializeOwnershipMaps()
	if h.OwnershipStateFile == "" {
		return nil
	}
	info, err := os.Lstat(h.OwnershipStateFile)
	if os.IsNotExist(err) {
		h.ownershipLoaded = true
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect ingress ownership state: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("ingress ownership state must be a private regular file")
	}
	raw, err := os.ReadFile(h.OwnershipStateFile)
	if err != nil {
		return fmt.Errorf("read ingress ownership state: %w", err)
	}
	var state ownershipState
	if err := json.Unmarshal(raw, &state); err != nil || state.Version != 1 {
		return fmt.Errorf("decode ingress ownership state: invalid version or JSON")
	}
	h.peers = nonNilMap(state.Peers)
	h.cidrs = nonNilMap(state.CIDRs)
	h.clients = nonNilMap(state.Clients)
	h.peerOwners = nonNilMap(state.PeerOwners)
	h.clientOwners = nonNilMap(state.ClientOwners)
	h.ownershipLoaded = true
	return nil
}

func (h *LinuxHelper) initializeOwnershipMaps() {
	if h.peers == nil {
		h.peers = make(map[string]string)
	}
	if h.cidrs == nil {
		h.cidrs = make(map[string]string)
	}
	if h.clients == nil {
		h.clients = make(map[string]string)
	}
	if h.peerOwners == nil {
		h.peerOwners = make(map[string]string)
	}
	if h.clientOwners == nil {
		h.clientOwners = make(map[string]string)
	}
}

func nonNilMap(value map[string]string) map[string]string {
	if value == nil {
		return make(map[string]string)
	}
	return value
}

func (h *LinuxHelper) persistOwnershipStateLocked() error {
	if h.OwnershipStateFile == "" {
		return nil
	}
	directory := filepath.Dir(h.OwnershipStateFile)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return err
	}
	raw, err := json.Marshal(ownershipState{Version: 1, Peers: h.peers, CIDRs: h.cidrs, Clients: h.clients, PeerOwners: h.peerOwners, ClientOwners: h.clientOwners})
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(directory, ".ownership-*")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(raw); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return err
	}
	if err := temp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, h.OwnershipStateFile); err != nil {
		return err
	}
	dir, err := os.Open(directory)
	if err == nil {
		err = dir.Sync()
		dir.Close()
	}
	return err
}

func (h *LinuxHelper) EnsureInterface(ctx context.Context) error {
	h.mutationMu.Lock()
	defer h.mutationMu.Unlock()

	if h.Runner == nil || h.Interface == "" {
		return ErrHelperUnavailable
	}
	gatewayAddress := h.GatewayAddress
	if gatewayAddress == "" {
		gatewayAddress = "10.250.0.1/24"
	}
	if h.PrivateKeyFile == "" || h.ListenPort < 1 || h.ListenPort > 65535 {
		return fmt.Errorf("wireguard private key file and listen port are required")
	}
	if _, _, _, _, err := h.networkPolicy(); err != nil {
		return err
	}
	if err := h.ensureHostInputPolicy(ctx); err != nil {
		return h.failClosed(ctx, err)
	}
	if err := h.ensureIPv4Forwarding(ctx); err != nil {
		return err
	}
	if _, err := h.Runner.Run(ctx, "wg", "show", h.Interface); err != nil {
		if out, createErr := h.Runner.Run(ctx, "ip", "link", "add", "dev", h.Interface, "type", "wireguard"); createErr != nil {
			return commandError("create wireguard interface", out, createErr)
		}
	}
	for _, cmd := range [][]string{
		{"ip", "address", "replace", gatewayAddress, "dev", h.Interface},
		{"wg", "set", h.Interface, "private-key", h.PrivateKeyFile, "listen-port", fmt.Sprint(h.ListenPort)},
		{"nft", "add", "table", "inet", "cyberfield"},
		{"nft", "add", "chain", "inet", "cyberfield", "forward"},
		{"nft", "add", "set", "inet", "cyberfield", "sandbox_cidrs", "{", "type", "ipv4_addr", ";", "flags", "interval", ";", "}"},
	} {
		if out, err := h.Runner.Run(ctx, cmd[0], cmd[1:]...); err != nil && !strings.Contains(strings.ToLower(string(out)), "exists") {
			return commandError("initialize ingress firewall", out, err)
		}
	}
	if err := h.ensureForwardingPolicy(ctx); err != nil {
		return h.failClosed(ctx, err)
	}
	if out, err := h.Runner.Run(ctx, "ip", "link", "set", "dev", h.Interface, "up"); err != nil {
		return commandError("enable wireguard interface", out, err)
	}
	return nil
}

func (h *LinuxHelper) failClosed(ctx context.Context, policyErr error) error {
	if out, err := h.Runner.Run(ctx, "ip", "link", "set", "dev", h.Interface, "down"); err != nil {
		return fmt.Errorf("%w; additionally failed to disable unguarded wireguard interface: %v", policyErr, commandError("disable wireguard interface", out, err))
	}
	return policyErr
}

func (h *LinuxHelper) ensureForwardingPolicy(ctx context.Context) error {
	const chain = "CYBERFIELD-INGRESS"
	if out, err := h.Runner.Run(ctx, "iptables", "-w", "-N", chain); err != nil && !strings.Contains(strings.ToLower(string(out)), "exists") {
		return commandError("create ingress forwarding chain", out, err)
	}
	if _, err := h.Runner.Run(ctx, "iptables", "-w", "-C", chain, "-i", h.Interface, "-j", "DROP"); err != nil {
		if out, appendErr := h.Runner.Run(ctx, "iptables", "-w", "-A", chain, "-i", h.Interface, "-j", "DROP"); appendErr != nil {
			return commandError("configure ingress default deny", out, appendErr)
		}
	}
	return h.ensureFirstUniqueJump(ctx, "DOCKER-USER", chain,
		"inspect ingress forwarding chain position",
		"attach ingress forwarding chain",
		"remove duplicate ingress forwarding chain",
	)
}

func (h *LinuxHelper) ensureHostInputPolicy(ctx context.Context) error {
	const chain = "CYBERFIELD-INGRESS-INPUT"
	dropRule := "-i " + h.Interface + " -j DROP"
	if out, err := h.Runner.Run(ctx, "iptables", "-w", "-N", chain); err != nil && !strings.Contains(strings.ToLower(string(out)), "exists") {
		return commandError("create ingress host input chain", out, err)
	}
	chainOutput, err := h.Runner.Run(ctx, "iptables", "-w", "-S", chain)
	if err != nil {
		return commandError("inspect ingress host input rules", chainOutput, err)
	}
	chainRules := iptablesChainRules(chainOutput, chain)
	if len(chainRules) == 0 || chainRules[0] != dropRule {
		if out, insertErr := h.Runner.Run(ctx, "iptables", "-w", "-I", chain, "1", "-i", h.Interface, "-j", "DROP"); insertErr != nil {
			return commandError("configure ingress host input default deny", out, insertErr)
		}
		chainRules = append([]string{dropRule}, chainRules...)
	}
	for len(chainRules) > 1 {
		if out, deleteErr := h.Runner.Run(ctx, "iptables", "-w", "-D", chain, "2"); deleteErr != nil {
			return commandError("remove unexpected ingress host input rule", out, deleteErr)
		}
		chainRules = append(chainRules[:1], chainRules[2:]...)
	}

	return h.ensureFirstUniqueJump(ctx, "INPUT", chain,
		"inspect ingress host input chain position",
		"attach ingress host input chain",
		"remove duplicate ingress host input chain",
	)
}

func (h *LinuxHelper) ensureFirstUniqueJump(ctx context.Context, sourceChain, targetChain, inspectAction, attachAction, removeAction string) error {
	output, err := h.Runner.Run(ctx, "iptables", "-w", "-S", sourceChain)
	if err != nil {
		return commandError(inspectAction, output, err)
	}
	rules := iptablesChainRules(output, sourceChain)
	wantJump := "-j " + targetChain
	inserted := len(rules) == 0 || rules[0] != wantJump
	if inserted {
		if out, insertErr := h.Runner.Run(ctx, "iptables", "-w", "-I", sourceChain, "1", "-j", targetChain); insertErr != nil {
			return commandError(attachAction, out, insertErr)
		}
	}
	for index := len(rules) - 1; index >= 0; index-- {
		if rules[index] != wantJump || (!inserted && index == 0) {
			continue
		}
		position := index + 1
		if inserted {
			position++
		}
		if out, deleteErr := h.Runner.Run(ctx, "iptables", "-w", "-D", sourceChain, strconv.Itoa(position)); deleteErr != nil {
			return commandError(removeAction, out, deleteErr)
		}
	}
	return nil
}

func (h *LinuxHelper) ensureIPv4Forwarding(ctx context.Context) error {
	out, err := h.Runner.Run(ctx, "sysctl", "-n", "net.ipv4.ip_forward")
	if err != nil {
		return commandError("inspect IPv4 forwarding", out, err)
	}
	if strings.TrimSpace(string(out)) == "1" {
		return nil
	}
	out, err = h.Runner.Run(ctx, "sysctl", "-w", "net.ipv4.ip_forward=1")
	if err != nil {
		return commandError("enable IPv4 forwarding", out, err)
	}
	return nil
}

func (h *LinuxHelper) Apply(ctx context.Context, req ApplyRequest) (Operation, error) {
	h.mutationMu.Lock()
	defer h.mutationMu.Unlock()

	if h.Runner == nil || h.Interface == "" {
		return Operation{}, ErrHelperUnavailable
	}
	if err := h.validateApplyRequest(req); err != nil {
		return Operation{}, err
	}
	client := req.ClientAddress.Addr().String()
	h.mu.Lock()
	h.initializeOwnershipMaps()
	if owner := h.clientOwners[client]; owner != "" && owner != req.LeaseID {
		h.mu.Unlock()
		return Operation{}, fmt.Errorf("Runner client address is owned by %s", owner)
	}
	if owner := h.peerOwners[req.ClientPublicKey]; owner != "" && owner != req.LeaseID {
		h.mu.Unlock()
		return Operation{}, fmt.Errorf("WireGuard peer is owned by %s", owner)
	}
	// Persist the lease-scoped intent first. Reverse ownership is committed only
	// after every network mutation succeeds, so failed stale applies cannot fence
	// out the lease that currently owns a reused peer or address.
	h.peers[req.LeaseID] = req.ClientPublicKey
	h.cidrs[req.LeaseID] = req.SandboxCIDR.String()
	h.clients[req.LeaseID] = client
	persistErr := h.persistOwnershipStateLocked()
	h.mu.Unlock()
	if persistErr != nil {
		return Operation{}, fmt.Errorf("persist ingress ownership before apply: %w", persistErr)
	}
	if out, err := h.Runner.Run(ctx, "wg", "set", h.Interface, "peer", req.ClientPublicKey, "allowed-ips", req.ClientAddress.String()); err != nil {
		return Operation{}, commandError("configure wireguard peer", out, err)
	}
	if out, err := h.Runner.Run(ctx, "ip", "route", "replace", req.ClientAddress.String(), "dev", h.Interface); err != nil {
		return Operation{}, commandError("configure Runner client route", out, err)
	}
	if out, err := h.Runner.Run(ctx, "nft", "add", "element", "inet", "cyberfield", "sandbox_cidrs", "{", req.SandboxCIDR.String(), "}"); err != nil && !strings.Contains(strings.ToLower(string(out)), "exists") {
		return Operation{}, commandError("configure nftables rule", out, err)
	}
	comment := "cyberfield:" + req.LeaseID
	for _, rule := range [][]string{
		{"-i", h.Interface, "-s", client, "-d", req.SandboxCIDR.String(), "-m", "comment", "--comment", comment, "-j", "ACCEPT"},
		{"-o", h.Interface, "-d", client, "-s", req.SandboxCIDR.String(), "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-m", "comment", "--comment", comment, "-j", "ACCEPT"},
	} {
		check := append([]string{"-w", "-C", "CYBERFIELD-INGRESS"}, rule...)
		if _, err := h.Runner.Run(ctx, "iptables", check...); err != nil {
			insert := append([]string{"-w", "-I", "CYBERFIELD-INGRESS", "1"}, rule...)
			if out, insertErr := h.Runner.Run(ctx, "iptables", insert...); insertErr != nil {
				return Operation{}, commandError("configure ingress forwarding rule", out, insertErr)
			}
		}
	}
	h.mu.Lock()
	h.peerOwners[req.ClientPublicKey] = req.LeaseID
	h.clientOwners[client] = req.LeaseID
	persistErr = h.persistOwnershipStateLocked()
	h.mu.Unlock()
	if persistErr != nil {
		return Operation{}, fmt.Errorf("commit ingress ownership after apply: %w", persistErr)
	}
	return Operation{ID: "wg-" + hex.EncodeToString([]byte(req.LeaseID)), State: OperationApplied, PeerPresent: true, RulesPresent: true}, nil
}
func (h *LinuxHelper) Observe(ctx context.Context, id string) (Operation, error) {
	if h.Runner == nil {
		return Operation{}, ErrHelperUnavailable
	}
	out, err := h.Runner.Run(ctx, "wg", "show", h.Interface, "peers")
	if err != nil {
		return Operation{}, fmt.Errorf("observe wireguard: %w", err)
	}
	return Operation{ID: id, State: OperationApplied, PeerPresent: strings.TrimSpace(string(out)) != ""}, nil
}
func (h *LinuxHelper) Revoke(ctx context.Context, req RevokeRequest) (Operation, error) {
	h.mutationMu.Lock()
	defer h.mutationMu.Unlock()

	if h.Runner == nil {
		return Operation{}, ErrHelperUnavailable
	}
	id := req.LeaseID
	publicKey := req.ClientPublicKey
	h.mu.Lock()
	if publicKey == "" && h.peers != nil && h.peers[id] != "" {
		publicKey = h.peers[id]
	}
	storedClient := h.clients[id]
	peerOwner, peerTracked := h.peerOwners[publicKey]
	h.mu.Unlock()
	clientPrefix := req.ClientAddress.String()
	if storedClient != "" {
		clientPrefix = storedClient + "/32"
	}
	if !peerTracked || peerOwner == id {
		if out, err := h.Runner.Run(ctx, "wg", "set", h.Interface, "peer", publicKey, "remove"); err != nil {
			return Operation{}, commandError("remove wireguard peer", out, err)
		}
	}
	clientAddress := strings.TrimSuffix(clientPrefix, "/32")
	h.mu.Lock()
	clientOwner, clientTracked := h.clientOwners[clientAddress]
	h.mu.Unlock()
	if !clientTracked || clientOwner == id {
		if out, err := h.Runner.Run(ctx, "ip", "route", "del", clientPrefix, "dev", h.Interface); err != nil && !routeMissing(out) {
			return Operation{}, commandError("remove Runner client route", out, err)
		}
	}
	h.mu.Lock()
	cidr := req.SandboxCIDR.String()
	if h.cidrs != nil && h.cidrs[id] != "" {
		cidr = h.cidrs[id]
	}
	if cidr == "" {
		return Operation{}, ErrInvalidProfile
	}
	preserveCIDR := req.PreserveSandboxCIDR
	if !preserveCIDR {
		for leaseID, leaseCIDR := range h.cidrs {
			if leaseID != id && leaseCIDR == cidr {
				preserveCIDR = true
				break
			}
		}
	}
	h.mu.Unlock()
	if !preserveCIDR {
		if out, err := h.Runner.Run(ctx, "nft", "delete", "element", "inet", "cyberfield", "sandbox_cidrs", "{", cidr, "}"); err != nil && !nftElementMissing(out) {
			return Operation{}, fmt.Errorf("remove nftables lease rule: %w: %s", err, strings.TrimSpace(string(out)))
		}
	}
	h.mu.Lock()
	client := req.ClientAddress.Addr().String()
	if storedClient != "" {
		client = storedClient
	}
	h.mu.Unlock()
	if client != "" {
		comment := "cyberfield:" + id
		for _, args := range [][]string{
			{"-w", "-D", "CYBERFIELD-INGRESS", "-i", h.Interface, "-s", client, "-d", cidr, "-m", "comment", "--comment", comment, "-j", "ACCEPT"},
			{"-w", "-D", "CYBERFIELD-INGRESS", "-o", h.Interface, "-d", client, "-s", cidr, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-m", "comment", "--comment", comment, "-j", "ACCEPT"},
		} {
			if out, err := h.Runner.Run(ctx, "iptables", args...); err != nil && !iptablesRuleMissing(out) {
				return Operation{}, fmt.Errorf("remove ingress forwarding rule: %w: %s", err, strings.TrimSpace(string(out)))
			}
		}
	}
	h.mu.Lock()
	delete(h.peers, id)
	delete(h.cidrs, id)
	delete(h.clients, id)
	if h.peerOwners[publicKey] == id {
		delete(h.peerOwners, publicKey)
	}
	if h.clientOwners[client] == id {
		delete(h.clientOwners, client)
	}
	persistErr := h.persistOwnershipStateLocked()
	h.mu.Unlock()
	if persistErr != nil {
		return Operation{}, fmt.Errorf("persist ingress ownership after revoke: %w", persistErr)
	}
	return Operation{ID: id, State: OperationApplied}, nil
}

func (h *LinuxHelper) Readiness(ctx context.Context) (AgentHealth, error) {
	h.mutationMu.Lock()
	defer h.mutationMu.Unlock()

	if h.Runner == nil || h.Interface == "" || h.PrivateKeyFile == "" || h.ListenPort < 1 || h.ListenPort > 65535 {
		return AgentHealth{}, ErrHelperUnavailable
	}
	gatewayAddress := h.GatewayAddress
	if gatewayAddress == "" {
		gatewayAddress = "10.250.0.1/24"
	}
	configuredPublicKey, err := wireguardPublicKey(h.PrivateKeyFile)
	if err != nil {
		return AgentHealth{}, fmt.Errorf("derive configured wireguard public key: %w", err)
	}
	if out, err := h.Runner.Run(ctx, "wg", "show", h.Interface); err != nil {
		return AgentHealth{}, commandError("inspect wireguard interface", out, err)
	}
	linkOutput, err := h.Runner.Run(ctx, "ip", "-o", "link", "show", "dev", h.Interface)
	if err != nil {
		return AgentHealth{}, commandError("inspect wireguard link state", linkOutput, err)
	}
	if !interfaceLinkUp(linkOutput) {
		return AgentHealth{}, fmt.Errorf("wireguard interface %s is down", h.Interface)
	}
	addressOutput, err := h.Runner.Run(ctx, "ip", "-4", "-o", "address", "show", "dev", h.Interface)
	if err != nil {
		return AgentHealth{}, commandError("inspect wireguard address", addressOutput, err)
	}
	if !hasInterfaceAddress(addressOutput, gatewayAddress) {
		return AgentHealth{}, fmt.Errorf("wireguard interface %s does not have configured address %s", h.Interface, gatewayAddress)
	}
	publicKeyOutput, err := h.Runner.Run(ctx, "wg", "show", h.Interface, "public-key")
	if err != nil {
		return AgentHealth{}, commandError("inspect wireguard public key", publicKeyOutput, err)
	}
	actualPublicKey := strings.TrimSpace(string(publicKeyOutput))
	if actualPublicKey != configuredPublicKey {
		return AgentHealth{}, fmt.Errorf("wireguard public key does not match configured private key")
	}
	listenPortOutput, err := h.Runner.Run(ctx, "wg", "show", h.Interface, "listen-port")
	if err != nil {
		return AgentHealth{}, commandError("inspect wireguard listen port", listenPortOutput, err)
	}
	actualListenPort, err := strconv.Atoi(strings.TrimSpace(string(listenPortOutput)))
	if err != nil || actualListenPort != h.ListenPort {
		return AgentHealth{}, fmt.Errorf("wireguard listen port is %q, expected %d", strings.TrimSpace(string(listenPortOutput)), h.ListenPort)
	}
	forwardingOutput, err := h.Runner.Run(ctx, "sysctl", "-n", "net.ipv4.ip_forward")
	if err != nil {
		return AgentHealth{}, commandError("inspect IPv4 forwarding", forwardingOutput, err)
	}
	if strings.TrimSpace(string(forwardingOutput)) != "1" {
		return AgentHealth{}, fmt.Errorf("IPv4 forwarding is disabled")
	}
	inputRules, err := h.Runner.Run(ctx, "iptables", "-w", "-S", "INPUT")
	if err != nil {
		return AgentHealth{}, commandError("inspect ingress host input chain position", inputRules, err)
	}
	if !iptablesFirstUniqueJump(inputRules, "INPUT", "CYBERFIELD-INGRESS-INPUT") {
		return AgentHealth{}, fmt.Errorf("ingress host input chain is not attached as the first INPUT rule")
	}
	inputChainRules, err := h.Runner.Run(ctx, "iptables", "-w", "-S", "CYBERFIELD-INGRESS-INPUT")
	if err != nil {
		return AgentHealth{}, commandError("inspect ingress host input default deny position", inputChainRules, err)
	}
	inputChainRuleSet := iptablesChainRules(inputChainRules, "CYBERFIELD-INGRESS-INPUT")
	if len(inputChainRuleSet) != 1 || inputChainRuleSet[0] != "-i "+h.Interface+" -j DROP" {
		return AgentHealth{}, fmt.Errorf("ingress host input default deny is not the exact owned rule set")
	}
	forwardingRules, err := h.Runner.Run(ctx, "iptables", "-w", "-S", "DOCKER-USER")
	if err != nil {
		return AgentHealth{}, commandError("inspect ingress forwarding chain position", forwardingRules, err)
	}
	if !iptablesFirstUniqueJump(forwardingRules, "DOCKER-USER", "CYBERFIELD-INGRESS") {
		return AgentHealth{}, fmt.Errorf("ingress forwarding chain is not the unique first DOCKER-USER rule")
	}
	checks := []struct {
		action  string
		command []string
	}{
		{"inspect ingress default deny", []string{"iptables", "-w", "-C", "CYBERFIELD-INGRESS", "-i", h.Interface, "-j", "DROP"}},
		{"inspect ingress Sandbox set", []string{"nft", "list", "set", "inet", "cyberfield", "sandbox_cidrs"}},
	}
	for _, check := range checks {
		if out, err := h.Runner.Run(ctx, check.command[0], check.command[1:]...); err != nil {
			return AgentHealth{}, commandError(check.action, out, err)
		}
	}
	return AgentHealth{Ready: true, Interface: h.Interface, Address: gatewayAddress, PublicKey: actualPublicKey, ListenPort: actualListenPort}, nil
}

func iptablesFirstUniqueJump(output []byte, chain, target string) bool {
	rules := iptablesChainRules(output, chain)
	want := "-j " + target
	if len(rules) == 0 || rules[0] != want {
		return false
	}
	for _, rule := range rules[1:] {
		if rule == want {
			return false
		}
	}
	return true
}

func iptablesChainRules(output []byte, chain string) []string {
	wantPrefix := "-A " + chain + " "
	var rules []string
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, wantPrefix) {
			rules = append(rules, strings.TrimPrefix(line, wantPrefix))
		}
	}
	return rules
}

func (h *LinuxHelper) validateApplyRequest(req ApplyRequest) error {
	gateway, clients, sandboxes, sandboxPrefixBits, err := h.networkPolicy()
	if err != nil {
		return err
	}
	if req.ClientPublicKey == "" || !req.ClientAddress.IsValid() || !req.ClientAddress.Addr().Is4() || req.ClientAddress.Bits() != 32 {
		return fmt.Errorf("invalid Runner client address")
	}
	client := req.ClientAddress.Addr()
	if !clients.Contains(client) || client == gateway.Addr() || client == clients.Masked().Addr() || client == clients.Masked().Addr().Next() || client == lastIPv4Address(clients) {
		return fmt.Errorf("Runner client address is outside the usable client pool")
	}
	if !req.SandboxCIDR.IsValid() || !req.SandboxCIDR.Addr().Is4() || req.SandboxCIDR != req.SandboxCIDR.Masked() || req.SandboxCIDR.Bits() != sandboxPrefixBits || !sandboxes.Contains(req.SandboxCIDR.Addr()) {
		return fmt.Errorf("Sandbox CIDR must be one managed /%d allocation", sandboxPrefixBits)
	}
	if req.SandboxCIDR.Overlaps(clients) || req.SandboxCIDR.Overlaps(gateway.Masked()) {
		return fmt.Errorf("Sandbox CIDR overlaps the Runner client or gateway network")
	}
	return nil
}

func (h *LinuxHelper) networkPolicy() (netip.Prefix, netip.Prefix, netip.Prefix, int, error) {
	gatewayAddress := h.GatewayAddress
	if gatewayAddress == "" {
		gatewayAddress = "10.250.0.1/24"
	}
	gateway, err := netip.ParsePrefix(gatewayAddress)
	if err != nil || !gateway.Addr().Is4() {
		return netip.Prefix{}, netip.Prefix{}, netip.Prefix{}, 0, fmt.Errorf("gateway address must be an IPv4 prefix")
	}
	clients := gateway.Masked()
	if h.RunnerClientPool != "" {
		clients, err = netip.ParsePrefix(h.RunnerClientPool)
		if err != nil || !clients.Addr().Is4() || clients != clients.Masked() {
			return netip.Prefix{}, netip.Prefix{}, netip.Prefix{}, 0, fmt.Errorf("Runner client pool must be a masked IPv4 prefix")
		}
	}
	if clients.Bits() < 16 || clients.Bits() > 30 {
		return netip.Prefix{}, netip.Prefix{}, netip.Prefix{}, 0, fmt.Errorf("Runner client pool must be between /16 and /30")
	}
	sandboxAddressSpace := h.SandboxAddressSpace
	if sandboxAddressSpace == "" {
		sandboxAddressSpace = "10.0.0.0/8"
	}
	sandboxes, err := netip.ParsePrefix(sandboxAddressSpace)
	if err != nil || !sandboxes.Addr().Is4() || sandboxes != sandboxes.Masked() {
		return netip.Prefix{}, netip.Prefix{}, netip.Prefix{}, 0, fmt.Errorf("sandbox address space must be a masked IPv4 prefix")
	}
	sandboxPrefixBits := h.SandboxPrefixBits
	if sandboxPrefixBits == 0 {
		sandboxPrefixBits = 24
	}
	if sandboxPrefixBits <= sandboxes.Bits() || sandboxPrefixBits > 32 {
		return netip.Prefix{}, netip.Prefix{}, netip.Prefix{}, 0, fmt.Errorf("Sandbox prefix bits must be more specific than the managed address space")
	}
	return gateway, clients, sandboxes, sandboxPrefixBits, nil
}

func lastIPv4Address(prefix netip.Prefix) netip.Addr {
	octets := prefix.Masked().Addr().As4()
	value := binary.BigEndian.Uint32(octets[:]) | (^uint32(0) >> prefix.Bits())
	var last [4]byte
	binary.BigEndian.PutUint32(last[:], value)
	return netip.AddrFrom4(last)
}

func interfaceLinkUp(output []byte) bool {
	value := string(output)
	start := strings.IndexByte(value, '<')
	end := strings.IndexByte(value, '>')
	if start < 0 || end <= start {
		return false
	}
	up := false
	for _, flag := range strings.Split(value[start+1:end], ",") {
		if flag == "UP" {
			up = true
			break
		}
	}
	fields := strings.Fields(value[end+1:])
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] == "state" {
			return up && fields[i+1] != "DOWN"
		}
	}
	return false
}

func wireguardPublicKey(privateKeyFile string) (string, error) {
	encodedPrivateKey, err := os.ReadFile(privateKeyFile)
	if err != nil {
		return "", err
	}
	privateKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(encodedPrivateKey)))
	if err != nil {
		return "", fmt.Errorf("decode private key: %w", err)
	}
	if len(privateKey) != 32 {
		return "", fmt.Errorf("private key must decode to 32 bytes")
	}
	defer clear(privateKey)
	key, err := ecdh.X25519().NewPrivateKey(privateKey)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(key.PublicKey().Bytes()), nil
}

func hasInterfaceAddress(output []byte, expected string) bool {
	fields := strings.Fields(string(output))
	for i := 0; i+1 < len(fields); i++ {
		if fields[i] == "inet" && fields[i+1] == expected {
			return true
		}
	}
	return false
}

func nftElementMissing(out []byte) bool {
	message := strings.ToLower(string(out))
	return strings.Contains(message, "no such file or directory") || strings.Contains(message, "no such element") || strings.Contains(message, "element does not exist")
}

func iptablesRuleMissing(out []byte) bool {
	message := strings.ToLower(string(out))
	return strings.Contains(message, "bad rule") && strings.Contains(message, "matching rule")
}

func routeMissing(out []byte) bool {
	message := strings.ToLower(string(out))
	return strings.Contains(message, "no such process") || strings.Contains(message, "no such file or directory")
}

func commandError(action string, out []byte, err error) error {
	diagnostics := strings.TrimSpace(string(out))
	if diagnostics == "" {
		return fmt.Errorf("%s: %w", action, err)
	}
	return fmt.Errorf("%s: %w: %s", action, err, diagnostics)
}

var _ Helper = (*LinuxHelper)(nil)

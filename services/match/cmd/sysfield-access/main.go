// Command sysfield-access is the standalone WireGuard data plane: a privileged
// process that owns one TUN device and answers three data-plane questions over
// HTTP for the unprivileged control plane (sysfield-match):
//
//   - GET  /v2/info                 → its public key and advertised endpoint
//   - POST /v2/peers                → register a peer (public key + allowed IPs)
//   - DELETE /v2/peers/{public_key} → remove a peer
//
// It knows nothing about the control plane's competition domain — none of its
// domain vocabulary appears anywhere in this package. The control plane owns
// all of that and serializes the WireGuard configuration it hands to peers.
//
// Privilege requirements (for the operator, not this code): creating the TUN
// device needs /dev/net/tun and CAP_NET_ADMIN, and reaching the host's
// environment networks needs host networking. The compose service provides
// those (C3b-2); this process only consumes them.
package main

import (
	"context"
	"errors"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
	"log"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	configenv.MustUseCurrent()
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "sysfield-access:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	tunName = cfg.tunName

	id, generated, err := loadIdentity(cfg.privateKeyHex)
	if err != nil {
		return err
	}
	if generated {
		log.Print("generated an ephemeral WireGuard identity; configure SYSFIELD_WG_PRIVATE_KEY for a stable identity across restarts")
	}

	store := newPeerStore()
	dev, err := newDevice(store)
	if err != nil {
		return err
	}
	defer dev.Close()

	if err := dev.IpcSetOperation(strings.NewReader(deviceConfig(id.privateKeyHex, cfg.wgPort))); err != nil {
		return fmt.Errorf("configure device: %w", err)
	}
	if err := dev.Up(); err != nil {
		return fmt.Errorf("bring device up: %w", err)
	}
	scope, err := loadPeerScope()
	if err != nil {
		return err
	}
	if scope != nil {
		if err := scope.start(); err != nil {
			return err
		}
		defer scope.stop()
	}
	if err := setupRoutingForScope(cfg.forwardPolicy, cfg.wgPort, scope != nil); err != nil {
		return err
	}
	// Best-effort: remove our FORWARD accept rules when the process exits, so a
	// restart (or a teardown) never leaves a stale accept behind on the host.
	defer cleanupRoutingForScope(cfg.forwardPolicy, cfg.wgPort, scope != nil)

	handler := newServer(id, cfg.endpoint, cfg.controlToken, dev, store)
	handler.scope = scope

	httpServer := &http.Server{Addr: cfg.listenAddr, Handler: handler}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		errCh <- httpServer.Shutdown(shutdownCtx)
	}()

	log.Printf("sysfield-access listening on %s, advertising endpoint %s", cfg.listenAddr, cfg.endpoint)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return <-errCh
}

// overlayGatewayCIDR is the address this data plane owns on its TUN device —
// the overlay's gateway. Contestants get 100.64.0.2..254 (see
// core/access.DeriveTunnelIP), so .1 is reserved for the data plane itself.
const overlayGatewayCIDR = "100.64.0.1/24"

// overlayCIDR is the whole contestant overlay subnet, the source range the
// data plane SNATs when forwarding toward environment networks.
const overlayCIDR = "100.64.0.0/24"

const (
	// environmentCIDR is the address space environment networks are carved from
	// (10.204.0.0/14 → 1024 /24 slots). The control plane allocates one slot per
	// generation; this pins the base range the HCL cidrsubnet's from.
	environmentCIDR = "10.204.0.0/14"
	// managementCIDR covers Docker bridge networks and the host's management
	// services; contestants must never reach it.
	managementCIDR = "172.16.0.0/12"
	// dshCIDR is the contestant driver container's subnet; it is treated as
	// untrusted the same way the overlay is.
	dshCIDR = "172.30.252.0/24"
)

// setupRouting makes the tunnel actually reach the environment networks the
// control plane registers peers against. It owns the overlay gateway address on
// the TUN device, MASQUERADEs every tunneled packet (source 100.64.0.0/24)
// to the host's own address — environment nodes have no route back to the
// overlay, so without SNAT they could never reply — installs the
// FORWARD-chain accept that lets decrypted traffic cross the host, and adds
// the isolation rules that keep the overlay (and the dsh driver) from reaching
// management services.
//
// IPv4 forwarding is a host precondition, not set here: under host networking
// the container's /proc/sys is read-only and Docker rejects host-net sysctls,
// so the operator must ensure net.ipv4.ip_forward=1 on the host.
func setupRouting(policy forwardPolicy, wgPort uint16) error {
	removeOwnedRoutingRules(wgPort)
	removeLegacyRoutingRules()

	// ip addr replace is idempotent (unlike add, which fails on a re-run).
	if out, err := exec.Command("ip", "addr", "replace", overlayGatewayCIDR, "dev", tunName).CombinedOutput(); err != nil {
		return fmt.Errorf("assign overlay gateway %s: %w: %s", overlayGatewayCIDR, err, out)
	}
	// The TUN comes up carrier-less; without this the device stays DOWN and
	// wireguard-go fails every decrypted write with "input/output error".
	if out, err := exec.Command("ip", "link", "set", tunName, "up").CombinedOutput(); err != nil {
		return fmt.Errorf("bring overlay device up: %w: %s", err, out)
	}
	if out, err := exec.Command("iptables", "-t", "nat", "-A", "POSTROUTING", "-s", overlayCIDR, "-j", "MASQUERADE").CombinedOutput(); err != nil {
		return fmt.Errorf("masquerade overlay %s: %w: %s", overlayCIDR, err, out)
	}
	if err := ensureInsertedRule("INPUT", []string{"-p", "udp", "--dport", fmt.Sprint(wgPort), "-j", "ACCEPT"}); err != nil {
		return fmt.Errorf("allow wireguard UDP port %d: %w", wgPort, err)
	}
	if err := installForwardRules(policy); err != nil {
		return err
	}
	// 隔离规则：overlay 与 dsh 只能访问环境网段，禁止触达管理面。规则按链去重
	// 后插入链首，先于任何后到的放行规则。
	for _, rule := range inputIsolationRules() {
		if err := ensureInsertedRule("INPUT", rule); err != nil {
			return err
		}
	}
	for _, rule := range forwardIsolationRules() {
		if err := ensureInsertedRule("FORWARD", rule); err != nil {
			return err
		}
	}
	for _, rule := range dshInputIsolationRules() {
		if err := ensureInsertedRule("INPUT", rule); err != nil {
			return err
		}
	}
	for _, rule := range dshForwardIsolationRules() {
		if err := ensureInsertedRule("FORWARD", rule); err != nil {
			return err
		}
	}
	// Docker 28+ rejects direct container-IP ingress in raw/PREROUTING,
	// before DOCKER-USER. Admit only already-decrypted/peer-filtered tunnel
	// traffic to the challenge pool; normal filter/NAT/isolation still apply.
	rule := authenticatedTunnelRawRule()
	if err := ensureInsertedTableRule(rule); err != nil {
		return err
	}
	return nil
}

// installForwardRules adds the FORWARD-chain accept rules that let decrypted
// overlay traffic cross the host toward the environment networks. It never
// touches the host's FORWARD default policy (-P) — it only inserts a
// narrowly-scoped accept into the chain the policy selects. The rules are
// idempotent (delete-then-add) and removable by cleanupRouting.
func installForwardRules(policy forwardPolicy) error {
	chain, err := resolveForwardChain(policy)
	if err != nil {
		return err
	}
	if chain == "" {
		// policy=none：由 operator 自己配置防火墙，数据面不碰。
		log.Printf("forward policy=none: skipping FORWARD accept rules (operator-managed firewall)")
		return nil
	}

	// 出站：overlay 源、从 cfwg0 入 → 放行转发到题目网络（含 NEW 连接）。
	if err := insertForwardRule(chain, "-s", overlayCIDR, "-i", tunName, "-j", "ACCEPT"); err != nil {
		return fmt.Errorf("allow overlay forward (in %s): %w", chain, err)
	}
	// 回程：conntrack 已建立/相关的连接回 cfwg0（不放开 NEW）。
	if err := insertForwardRule(chain, "-o", tunName, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT"); err != nil {
		return fmt.Errorf("allow overlay forward (out %s): %w", chain, err)
	}
	return nil
}

// inputIsolationRules drops traffic from the environment networks into the
// host (INPUT) that is not part of a NAT'd reply: environment nodes must not
// reach the host's own services, and the overlay must not reach the
// environment or management ranges except through the forward path.
func inputIsolationRules() [][]string {
	return [][]string{
		{"-i", tunName, "-j", "DROP"},
		{"-s", environmentCIDR, "-m", "conntrack", "!", "--ctstate", "ESTABLISHED,RELATED", "-j", "DROP"},
		{"-i", tunName, "-s", overlayCIDR, "-d", managementCIDR, "-j", "DROP"},
	}
}

// forwardIsolationRules drops forwarded traffic between the environment
// networks and management networks, and from the overlay into management.
func forwardIsolationRules() [][]string {
	return [][]string{
		{"-s", environmentCIDR, "-d", managementCIDR, "-j", "DROP"},
		{"-i", tunName, "-s", overlayCIDR, "-d", managementCIDR, "-j", "DROP"},
	}
}

// dshInputIsolationRules blocks the contestant driver container from reaching
// the observability and control-plane management ports on the host.
func dshInputIsolationRules() [][]string {
	return [][]string{
		{"-s", dshCIDR, "-p", "tcp", "-m", "multiport", "--dports", "3100,39090,9115,39876,39881", "-j", "DROP"},
	}
}

// dshForwardIsolationRules blocks the contestant driver container from
// reaching management networks via the forward path.
func dshForwardIsolationRules() [][]string {
	return [][]string{
		{"-s", dshCIDR, "-d", managementCIDR, "-j", "DROP"},
	}
}

// legacyInputIsolationRules are rules emitted by older releases that block
// the data plane's intended overlay-to-environment path. They are never active
// rules, but startup removes them so upgrading or restarting heals the host.
func legacyInputIsolationRules() [][]string {
	return [][]string{
		{"-i", tunName, "-s", overlayCIDR, "-d", environmentCIDR, "-j", "DROP"},
		{"-s", environmentCIDR, "-j", "DROP"},
		{"-s", environmentCIDR, "-m", "conntrack", "--ctstate", "NEW", "-j", "DROP"},
	}
}

type iptablesRule struct {
	table string
	chain string
	args  []string
}

func ownedRoutingRules(wgPort uint16) []iptablesRule {
	rules := []iptablesRule{
		authenticatedTunnelRawRule(),
		{table: "nat", chain: "POSTROUTING", args: []string{"-s", overlayCIDR, "-j", "MASQUERADE"}},
		{table: "filter", chain: "INPUT", args: []string{"-p", "udp", "--dport", fmt.Sprint(wgPort), "-j", "ACCEPT"}},
	}
	for _, rule := range inputIsolationRules() {
		rules = append(rules, iptablesRule{table: "filter", chain: "INPUT", args: rule})
	}
	for _, rule := range forwardIsolationRules() {
		rules = append(rules, iptablesRule{table: "filter", chain: "FORWARD", args: rule})
	}
	for _, rule := range dshInputIsolationRules() {
		rules = append(rules, iptablesRule{table: "filter", chain: "INPUT", args: rule})
	}
	for _, rule := range dshForwardIsolationRules() {
		rules = append(rules, iptablesRule{table: "filter", chain: "FORWARD", args: rule})
	}
	return rules
}

func removeOwnedRoutingRules(wgPort uint16) {
	for _, rule := range ownedRoutingRules(wgPort) {
		removeIptablesRule(rule)
	}
}

func removeLegacyRoutingRules() {
	for _, args := range legacyInputIsolationRules() {
		removeIptablesRule(iptablesRule{table: "filter", chain: "INPUT", args: args})
	}
}

func removeIptablesRule(rule iptablesRule) {
	args := []string{"-t", rule.table, "-D", rule.chain}
	args = append(args, rule.args...)
	for exec.Command("iptables", args...).Run() == nil {
	}
}

// ensureInsertedRule inserts a rule at the top of chain if it is not already
// present, so a restart never stacks duplicates and the drop wins over later
// accepts.
func ensureInsertedRule(chain string, rule []string) error {
	checkArgs := append([]string{"-C", chain}, rule...)
	if err := exec.Command("iptables", checkArgs...).Run(); err == nil {
		return nil
	}

	insertArgs := append([]string{"-I", chain, "1"}, rule...)
	if out, err := exec.Command("iptables", insertArgs...).CombinedOutput(); err != nil {
		return fmt.Errorf("insert %s rule %v: %w: %s", chain, rule, err, out)
	}
	return nil
}

// insertForwardRule deletes then inserts one rule at the top of chain, so a
// restart never stacks duplicates and our accept wins over later drops.
func insertForwardRule(chain string, rule ...string) error {
	del := append([]string{"-D", chain}, rule...)
	_ = exec.Command("iptables", del...).Run()
	add := append([]string{"-I", chain, "1"}, rule...)
	if out, err := exec.Command("iptables", add...).CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

// resolveForwardChain picks the filter-table chain the forward accept rules
// belong in, honoring the policy. An empty string means "install nothing"
// (forwardNone). auto prefers DOCKER-USER — Docker's reserved chain for
// operator rules, which survives daemon restarts — and degrades to FORWARD.
func resolveForwardChain(policy forwardPolicy) (string, error) {
	switch policy {
	case forwardNone:
		return "", nil
	case forwardDockerUser:
		if !chainExists("DOCKER-USER") {
			return "", fmt.Errorf("forward policy=docker-user but DOCKER-USER chain is absent")
		}
		return "DOCKER-USER", nil
	case forwardChain:
		return "FORWARD", nil
	default: // forwardAuto
		if chainExists("DOCKER-USER") {
			return "DOCKER-USER", nil
		}
		return "FORWARD", nil
	}
}

// chainExists reports whether the named filter-table chain exists. iptables -S
// prints the chain's rules (exit 0) and fails (exit 1) when the chain is absent.
// It is a var so tests can stub it without touching iptables.
var chainExists = func(chain string) bool {
	return exec.Command("iptables", "-S", chain).Run() == nil
}

// cleanupRouting removes the forward accept rules installForwardRules added. It
// is best-effort: failing to remove a rule on shutdown is not an error, and a
// duplicate -D on an already-removed rule is harmless.
func cleanupRouting(policy forwardPolicy, wgPort uint16) {
	removeOwnedRoutingRules(wgPort)
	removeLegacyRoutingRules()
	chain, err := resolveForwardChain(policy)
	if err != nil || chain == "" {
		return
	}
	_ = exec.Command("iptables", "-D", chain, "-s", overlayCIDR, "-i", tunName, "-j", "ACCEPT").Run()
	_ = exec.Command("iptables", "-D", chain, "-o", tunName, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT").Run()
}

func authenticatedTunnelRawRule() iptablesRule {
	return iptablesRule{table: "raw", chain: "PREROUTING", args: []string{"-i", tunName, "-s", overlayCIDR, "-d", environmentCIDR, "-m", "comment", "--comment", "sysfield-authenticated-tunnel", "-j", "ACCEPT"}}
}
func ensureInsertedTableRule(rule iptablesRule) error {
	check := append([]string{"-w", "5", "-t", rule.table, "-C", rule.chain}, rule.args...)
	if exec.Command("iptables", check...).Run() == nil {
		return nil
	}
	insert := append([]string{"-w", "5", "-t", rule.table, "-I", rule.chain, "1"}, rule.args...)
	if out, err := exec.Command("iptables", insert...).CombinedOutput(); err != nil {
		return fmt.Errorf("insert owned %s/%s rule: %w: %s", rule.table, rule.chain, err, out)
	}
	return nil
}

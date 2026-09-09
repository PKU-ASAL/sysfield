// Command cyberfield-wg is the standalone WireGuard data plane: a privileged
// process that owns one TUN device and answers three data-plane questions over
// HTTP for the unprivileged control plane (cyberfieldd):
//
//   - GET  /v1/info                 → its public key and advertised endpoint
//   - POST /v1/peers                → register a peer (public key + allowed IPs)
//   - DELETE /v1/peers/{public_key} → remove a peer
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
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "cyberfield-wg:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}

	id, generated, err := loadIdentity(cfg.privateKeyHex)
	if err != nil {
		return err
	}
	if generated {
		log.Printf("generated a new private key; set CYBERFIELD_WG_PRIVATE_KEY=%s to persist it across restarts (changing the key invalidates every already-issued peer config)", id.privateKeyHex)
	}

	dev, err := newDevice()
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
	if err := setupRouting(cfg.forwardPolicy); err != nil {
		return err
	}
	// Best-effort: remove our FORWARD accept rules when the process exits, so a
	// restart (or a teardown) never leaves a stale accept behind on the host.
	defer cleanupRouting(cfg.forwardPolicy)

	store := newPeerStore()
	handler := newServer(id, cfg.endpoint, dev, store)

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

	log.Printf("cyberfield-wg listening on %s, advertising endpoint %s", cfg.listenAddr, cfg.endpoint)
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

// setupRouting makes the tunnel actually reach the environment networks the
// control plane registers peers against. It owns the overlay gateway address on
// the TUN device, MASQUERADEs every tunneled packet (source 100.64.0.0/24)
// to the host's own address — environment nodes have no route back to the
// overlay, so without SNAT they could never reply — and installs the
// FORWARD-chain accept that lets decrypted traffic cross the host. It knows
// nothing about which competition networks exist: both rules cover the whole
// overlay, which is exactly what keeps this process competition-blind.
//
// IPv4 forwarding is a host precondition, not set here: under host networking
// the container's /proc/sys is read-only and Docker rejects host-net sysctls,
// so the operator must ensure net.ipv4.ip_forward=1 on the host.
func setupRouting(policy forwardPolicy) error {
	// ip addr replace is idempotent (unlike add, which fails on a re-run).
	if out, err := exec.Command("ip", "addr", "replace", overlayGatewayCIDR, "dev", tunName).CombinedOutput(); err != nil {
		return fmt.Errorf("assign overlay gateway %s: %w: %s", overlayGatewayCIDR, err, out)
	}
	// The TUN comes up carrier-less; without this the device stays DOWN and
	// wireguard-go fails every decrypted write with "input/output error".
	if out, err := exec.Command("ip", "link", "set", tunName, "up").CombinedOutput(); err != nil {
		return fmt.Errorf("bring overlay device up: %w: %s", err, out)
	}
	// Delete-then-add so a restart never stacks duplicate rules.
	_ = exec.Command("iptables", "-t", "nat", "-D", "POSTROUTING", "-s", overlayCIDR, "-j", "MASQUERADE").Run()
	if out, err := exec.Command("iptables", "-t", "nat", "-A", "POSTROUTING", "-s", overlayCIDR, "-j", "MASQUERADE").CombinedOutput(); err != nil {
		return fmt.Errorf("masquerade overlay %s: %w: %s", overlayCIDR, err, out)
	}
	if err := installForwardRules(policy); err != nil {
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
func cleanupRouting(policy forwardPolicy) {
	chain, err := resolveForwardChain(policy)
	if err != nil || chain == "" {
		return
	}
	_ = exec.Command("iptables", "-D", chain, "-s", overlayCIDR, "-i", tunName, "-j", "ACCEPT").Run()
	_ = exec.Command("iptables", "-D", chain, "-o", tunName, "-m", "conntrack", "--ctstate", "ESTABLISHED,RELATED", "-j", "ACCEPT").Run()
}

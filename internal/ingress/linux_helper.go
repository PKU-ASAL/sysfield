package ingress

import (
	"context"
	"encoding/hex"
	"fmt"
	"os/exec"
	"strings"
	"sync"
)

type CommandRunner interface {
	Run(context.Context, string, ...string) ([]byte, error)
}
type OSCommandRunner struct{}

func (OSCommandRunner) Run(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

type LinuxHelper struct {
	Runner                      CommandRunner
	Interface, GatewayPublicKey string
	mu                          sync.Mutex
	peers                       map[string]string
}

func (h *LinuxHelper) Apply(ctx context.Context, req ApplyRequest) (Operation, error) {
	if h.Runner == nil || h.Interface == "" || req.ClientPublicKey == "" || !req.ClientAddress.IsValid() || !req.SandboxCIDR.IsValid() {
		return Operation{}, ErrHelperUnavailable
	}
	if _, err := h.Runner.Run(ctx, "wg", "set", h.Interface, "peer", req.ClientPublicKey, "allowed-ips", req.ClientAddress.String()+"/32"); err != nil {
		return Operation{}, fmt.Errorf("configure wireguard peer: %w", err)
	}
	if _, err := h.Runner.Run(ctx, "nft", "add", "element", "inet", "cyberfield", "sandbox_cidrs", "{", req.SandboxCIDR.String(), "}"); err != nil {
		return Operation{}, fmt.Errorf("configure nftables rule: %w", err)
	}
	h.mu.Lock()
	if h.peers == nil {
		h.peers = make(map[string]string)
	}
	h.peers[req.LeaseID] = req.ClientPublicKey
	h.mu.Unlock()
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
func (h *LinuxHelper) Revoke(ctx context.Context, id, publicKey string) (Operation, error) {
	if h.Runner == nil {
		return Operation{}, ErrHelperUnavailable
	}
	h.mu.Lock()
	if publicKey == "" && h.peers != nil && h.peers[id] != "" {
		publicKey = h.peers[id]
	}
	h.mu.Unlock()
	if _, err := h.Runner.Run(ctx, "wg", "set", h.Interface, "peer", publicKey, "remove"); err != nil {
		return Operation{}, err
	}
	h.mu.Lock()
	delete(h.peers, id)
	h.mu.Unlock()
	return Operation{ID: id, State: OperationApplied}, nil
}

var _ Helper = (*LinuxHelper)(nil)

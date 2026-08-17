package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapters/ingress/agent"
	"github.com/pku-asal/cyberfield/internal/adapters/ingress/client"
)

type healthyHelper struct{}

func (healthyHelper) Readiness(context.Context) (agent.AgentHealth, error) {
	return agent.AgentHealth{Ready: true, Interface: "wg-cyberfield", Address: "10.250.0.1/24", PublicKey: "gateway-key", ListenPort: 51820}, nil
}

type healingCommandRunner struct {
	mu         sync.Mutex
	down       bool
	failNextUp bool
	upCalls    int
}

func (r *healingCommandRunner) Run(_ context.Context, name string, args ...string) ([]byte, error) {
	command := name + " " + strings.Join(args, " ")
	if command == "sysctl -n net.ipv4.ip_forward" {
		return []byte("1\n"), nil
	}
	if command == "ip link set dev wg-cyberfield up" {
		r.mu.Lock()
		defer r.mu.Unlock()
		r.upCalls++
		if r.failNextUp {
			r.failNextUp = false
			return []byte("temporary failure"), errors.New("exit status 1")
		}
		r.down = false
	}
	return nil, nil
}

func (r *healingCommandRunner) breakLinkAndFailFirstRepair() {
	r.mu.Lock()
	r.down = true
	r.failNextUp = true
	r.mu.Unlock()
}

func (r *healingCommandRunner) state() (bool, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.down, r.upCalls
}

func TestReconcileInterfaceRetriesAndRepairsDownLink(t *testing.T) {
	runner := &healingCommandRunner{}
	helper := &agent.LinuxHelper{
		Runner: runner, Interface: "wg-cyberfield", PrivateKeyFile: "/run/key", ListenPort: 51820,
		SandboxPrefixBits: 24,
	}
	requireNoError(t, helper.EnsureInterface(context.Background()))
	runner.breakLinkAndFailFirstRepair()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		reconcileInterface(ctx, time.Millisecond, helper.EnsureInterface)
		close(done)
	}()
	deadline := time.Now().Add(time.Second)
	for {
		down, calls := runner.state()
		if !down && calls >= 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("interface was not repaired after retry: down=%v up_calls=%d", down, calls)
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("reconciler did not stop with context")
	}
}

func requireNoError(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func (healthyHelper) Apply(context.Context, agent.ApplyRequest) (agent.Operation, error) {
	return agent.Operation{}, nil
}
func (healthyHelper) Observe(context.Context, string) (agent.Operation, error) {
	return agent.Operation{}, nil
}
func (healthyHelper) Revoke(context.Context, agent.RevokeRequest) (agent.Operation, error) {
	return agent.Operation{}, nil
}

func TestRunHealthCheckUsesAgentProtocolWithoutPrivateKey(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	socket := filepath.Join(t.TempDir(), "ingress.sock")
	serverDone := make(chan error, 1)
	go func() { serverDone <- agent.ServeUnix(ctx, socket, healthyHelper{}) }()
	deadline := time.Now().Add(time.Second)
	for {
		if err := (client.UnixClient{Path: socket}).Health(context.Background()); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("agent socket did not become ready")
		}
		time.Sleep(time.Millisecond)
	}

	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"-health-check", "-socket", socket}, &stdout); err != nil {
		t.Fatal(err)
	}
	if output := stdout.String(); !strings.Contains(output, `"ready":true`) || !strings.Contains(output, `"public_key":"gateway-key"`) {
		t.Fatalf("health output=%q", output)
	}

	cancel()
	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not stop")
	}
}

func TestRunRejectsInvalidSandboxAddressSpaceBeforePrivilegedCommands(t *testing.T) {
	privateKey := filepath.Join(t.TempDir(), "gateway.key")
	if err := os.WriteFile(privateKey, []byte("unused-in-config-validation\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	err := run(context.Background(), []string{
		"-private-key-file", privateKey,
		"-sandbox-address-space", "not-a-prefix",
	}, &bytes.Buffer{})
	if err == nil || !strings.Contains(err.Error(), "sandbox address space must be a masked IPv4 prefix") {
		t.Fatalf("expected sandbox address-space validation error, got %v", err)
	}
}

func TestValidateSocketModeRestrictsAccessToTrustedOwnerAndGroup(t *testing.T) {
	for _, mode := range []uint64{0o600, 0o660} {
		if err := validateSocketMode(mode); err != nil {
			t.Fatalf("mode %04o should be accepted: %v", mode, err)
		}
	}
	for _, mode := range []uint64{0o666, 0o777, 0o640, 0o6000} {
		if err := validateSocketMode(mode); err == nil {
			t.Fatalf("mode %04o should be rejected", mode)
		}
	}
}

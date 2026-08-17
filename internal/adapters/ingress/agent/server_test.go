package agent

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapters/ingress/client"
)

type readinessFakeHelper struct {
	*FakeHelper
	health AgentHealth
	err    error
}

func TestUnixHealthHonorsContextAfterConnecting(t *testing.T) {
	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "stalled.sock"))
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, acceptErr := listener.Accept()
		if acceptErr == nil {
			accepted <- conn
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- (client.UnixClient{Path: listener.Addr().String()}).Health(ctx) }()
	conn := <-accepted
	defer conn.Close()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected stalled health request to fail")
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("health request did not honor context deadline after connecting")
	}
}

func (h readinessFakeHelper) Readiness(context.Context) (AgentHealth, error) {
	return h.health, h.err
}

func TestUnixHealthCallsHelperReadiness(t *testing.T) {
	helper := readinessFakeHelper{FakeHelper: NewFakeHelper(), err: errors.New("default deny missing")}
	server, client := net.Pipe()
	defer client.Close()
	go serveUnixConn(context.Background(), server, helper)

	if err := json.NewEncoder(client).Encode(helperRequest{Op: "health"}); err != nil {
		t.Fatal(err)
	}
	var response helperResponse
	if err := json.NewDecoder(client).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.Error != "default deny missing" {
		t.Fatalf("health returned %q", response.Error)
	}
}

func TestUnixHealthReturnsActualGatewayState(t *testing.T) {
	want := AgentHealth{Ready: true, Interface: "wg-cyberfield", Address: "10.250.0.1/24", PublicKey: "gateway-key", ListenPort: 51820}
	helper := readinessFakeHelper{FakeHelper: NewFakeHelper(), health: want}
	server, client := net.Pipe()
	defer client.Close()
	go serveUnixConn(context.Background(), server, helper)

	if err := json.NewEncoder(client).Encode(helperRequest{Op: "health"}); err != nil {
		t.Fatal(err)
	}
	var response helperResponse
	if err := json.NewDecoder(client).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.Health == nil || *response.Health != want {
		t.Fatalf("health=%+v want %+v", response.Health, want)
	}
}

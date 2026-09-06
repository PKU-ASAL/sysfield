// Command cyberfield-wg is the standalone WireGuard data plane: a privileged
// process that owns one TUN device and answers three data-plane questions over
// HTTP for the unprivileged control plane (cyberfieldd):
//
//   - GET  /v1/info                 → its public key and advertised endpoint
//   - POST /v1/peers                → register a peer (public key + allowed IPs)
//   - DELETE /v1/peers/{public_key} → remove a peer
//
// It knows nothing about competitions — no team, assignment, campaign, window,
// or canary vocabulary appears anywhere in this package. The control plane owns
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

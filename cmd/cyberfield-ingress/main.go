package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"os/user"
	"strconv"
	"syscall"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapters/ingress/agent"
	"github.com/pku-asal/cyberfield/internal/adapters/ingress/client"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("cyberfield-ingress", flag.ContinueOnError)
	socket := flags.String("socket", "/run/cyberfield/ingress.sock", "Unix socket path")
	iface := flags.String("interface", "wg-cyberfield", "WireGuard interface")
	address := flags.String("gateway-address", "10.250.0.1/24", "WireGuard gateway address")
	clientPool := flags.String("runner-client-pool", "", "Runner client address pool (defaults to the gateway address prefix)")
	sandboxAddressSpace := flags.String("sandbox-address-space", "10.0.0.0/8", "managed Sandbox IPv4 address space")
	sandboxPrefixBits := flags.Int("sandbox-prefix-bits", 24, "managed Sandbox allocation prefix bits")
	reconcileInterval := flags.Duration("reconcile-interval", 30*time.Second, "host network reconciliation interval")
	privateKey := flags.String("private-key-file", "", "WireGuard private key file")
	ownershipState := flags.String("ownership-state-file", "/var/lib/cyberfield/ingress-ownership.json", "persistent peer and client ownership state")
	listenPort := flags.Int("listen-port", 51820, "WireGuard UDP listen port")
	socketMode := flags.String("socket-mode", "0660", "Unix socket mode in octal")
	socketGroup := flags.String("socket-group", "", "Unix socket group name")
	healthCheck := flags.Bool("health-check", false, "check the running ingress Agent and exit")
	healthTimeout := flags.Duration("health-timeout", 2*time.Second, "health check timeout")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *healthCheck {
		healthCtx, cancel := context.WithTimeout(ctx, *healthTimeout)
		defer cancel()
		health, err := (client.UnixClient{Path: *socket}).Readiness(healthCtx)
		if err != nil {
			return fmt.Errorf("ingress Agent is not ready: %w", err)
		}
		return json.NewEncoder(stdout).Encode(health)
	}
	if *privateKey == "" {
		return fmt.Errorf("-private-key-file is required")
	}
	if *reconcileInterval <= 0 {
		return fmt.Errorf("-reconcile-interval must be positive")
	}
	info, err := os.Stat(*privateKey)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("private key file must be a regular file inaccessible to group and others")
	}
	mode, err := strconv.ParseUint(*socketMode, 8, 32)
	if err != nil {
		return fmt.Errorf("-socket-mode must be an octal permission")
	}
	if err := validateSocketMode(mode); err != nil {
		return err
	}
	gid := -1
	if *socketGroup != "" {
		group, lookupErr := user.LookupGroup(*socketGroup)
		if lookupErr != nil {
			return fmt.Errorf("resolve socket group: %w", lookupErr)
		}
		gid, err = strconv.Atoi(group.Gid)
		if err != nil {
			return fmt.Errorf("parse socket group ID: %w", err)
		}
	}
	helper := &agent.LinuxHelper{
		Runner:              agent.OSCommandRunner{},
		Interface:           *iface,
		GatewayAddress:      *address,
		RunnerClientPool:    *clientPool,
		SandboxAddressSpace: *sandboxAddressSpace,
		SandboxPrefixBits:   *sandboxPrefixBits,
		PrivateKeyFile:      *privateKey,
		OwnershipStateFile:  *ownershipState,
		ListenPort:          *listenPort,
	}
	if err := helper.LoadOwnershipState(); err != nil {
		return err
	}
	if err := helper.EnsureInterface(ctx); err != nil {
		return err
	}
	reconcileCtx, stopReconcile := context.WithCancel(ctx)
	defer stopReconcile()
	go reconcileInterface(reconcileCtx, *reconcileInterval, helper.EnsureInterface)
	return agent.ServeUnixWithOptions(ctx, *socket, helper, agent.UnixServerOptions{Mode: os.FileMode(mode), GID: gid})
}

func validateSocketMode(mode uint64) error {
	if mode != 0o600 && mode != 0o660 {
		return fmt.Errorf("-socket-mode must be 0600 or 0660")
	}
	return nil
}

func reconcileInterface(ctx context.Context, interval time.Duration, ensure func(context.Context) error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := ensure(ctx); err != nil && ctx.Err() == nil {
				log.Printf("reconcile ingress host network: %v", err)
			}
		}
	}
}

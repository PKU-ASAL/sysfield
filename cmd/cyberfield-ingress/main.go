package main

import (
	"context"
	"flag"
	"github.com/pku-asal/cyberfield/internal/ingress"
	"log"
	"os/signal"
	"syscall"
)

func main() {
	socket := flag.String("socket", "/run/cyberfield/ingress.sock", "Unix socket path")
	iface := flag.String("interface", "wg-cyberfield", "WireGuard interface")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	h := &ingress.LinuxHelper{Runner: ingress.OSCommandRunner{}, Interface: *iface}
	if err := h.EnsureInterface(ctx); err != nil {
		log.Fatal(err)
	}
	if err := ingress.ServeUnix(ctx, *socket, h); err != nil {
		log.Fatal(err)
	}
}

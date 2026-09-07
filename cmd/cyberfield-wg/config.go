package main

import (
	"fmt"
	"net"
	"os"
	"strconv"
)

// config is everything the process needs, read from the environment with
// plain os.Getenv — no config framework. Defaults make a local run work: the
// control plane reaches the HTTP API on :39881, and peers reach the tunnel on
// 127.0.0.1:39820 (override CYBERFIELD_WG_ENDPOINT with the host-reachable
// address when running inside Docker with host networking).
type config struct {
	privateKeyHex string // 64 hex chars; empty means generate one at startup
	listenAddr    string // HTTP control address cyberfieldd talks to
	endpoint      string // advertised WireGuard endpoint for peers
	wgPort        uint16 // UDP port the device binds, taken from the endpoint
}

func loadConfig() (config, error) {
	endpoint := getenv("CYBERFIELD_WG_ENDPOINT", "127.0.0.1:39820")
	host, portStr, err := net.SplitHostPort(endpoint)
	if err != nil {
		return config{}, fmt.Errorf("CYBERFIELD_WG_ENDPOINT: want host:port: %w", err)
	}
	if host == "" {
		return config{}, fmt.Errorf("CYBERFIELD_WG_ENDPOINT: host must not be empty")
	}
	port, err := strconv.ParseUint(portStr, 10, 16)
	if err != nil || port == 0 {
		return config{}, fmt.Errorf("CYBERFIELD_WG_ENDPOINT: invalid port %q", portStr)
	}

	return config{
		privateKeyHex: os.Getenv("CYBERFIELD_WG_PRIVATE_KEY"),
		listenAddr:    getenv("CYBERFIELD_WG_LISTEN_ADDR", ":39881"),
		endpoint:      endpoint,
		wgPort:        uint16(port),
	}, nil
}

func getenv(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

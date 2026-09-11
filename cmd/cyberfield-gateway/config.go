package main

import (
	"fmt"
	"os"
)

// config is everything the gateway needs, read from the environment with plain
// os.Getenv — no config framework, matching cyberfieldd and cyberfield-wg.
type config struct {
	listenAddr    string // HTTP address the gateway binds
	masterKey     []byte // HMAC key shared with cyberfieldd (contestant token)
	databaseURL   string // PostgreSQL pool URL (assignment ownership)
	cyberfieldURL string // upstream for observations reads
	lokiURL       string // upstream for live telemetry reads (LogQL query_range)
}

func loadConfig() (config, error) {
	cfg := config{
		listenAddr:    getenv("CYBERFIELD_GATEWAY_LISTEN_ADDR", "127.0.0.1:39882"),
		masterKey:     []byte(os.Getenv("CYBERFIELD_MASTER_KEY")),
		databaseURL:   getenv("CYBERFIELD_DATABASE_URL", "postgres://cyberfield:cyberfield@localhost:5432/cyberfield?sslmode=disable"),
		cyberfieldURL: getenv("CYBERFIELD_GATEWAY_CYBERFIELD_URL", "http://cyberfieldd:39880"),
		lokiURL:       getenv("CYBERFIELD_GATEWAY_LOKI_URL", "http://loki:3100"),
	}
	if len(cfg.masterKey) < 32 {
		return config{}, fmt.Errorf("CYBERFIELD_MASTER_KEY must be at least 32 bytes (generate with `openssl rand -hex 32`); got %d", len(cfg.masterKey))
	}
	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

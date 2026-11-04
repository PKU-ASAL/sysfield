package main

import (
	"errors"
	"net/url"
	"os"
)

// config is everything the gateway needs, read from the environment with plain
// os.Getenv — no config framework, matching sysfield-match and sysfield-access.
type config struct {
	compressedRoot string
	listenAddr     string // HTTP address the gateway binds
	databaseURL    string // PostgreSQL pool URL (assignment ownership)
	sysfieldURL    string // upstream for observations reads
	lokiURL        string // upstream for live telemetry reads (LogQL query_range)
	grafanaURL     string // internal Grafana upstream behind sysfield auth proxy
	archiveRoot    string // read-only canonical archive root for NDJSON export
	authOrigin     string
	authMode       string // browser user sessions must match the control plane mode
}

func loadConfig() (config, error) {
	authMode := os.Getenv("SYSFIELD_AUTH_MODE")
	if authMode != "oidc" && authMode != "local" {
		return config{}, errors.New("SYSFIELD_AUTH_MODE must be oidc or local")
	}
	cfg := config{
		compressedRoot: os.Getenv("SYSFIELD_OBS_COMPRESSED_ROOT"),
		listenAddr:     getenv("SYSFIELD_GATEWAY_LISTEN_ADDR", "127.0.0.1:39882"),
		databaseURL:    getenv("SYSFIELD_DATABASE_URL", "postgres://sysfield:sysfield@localhost:5432/sysfield?sslmode=disable"),
		sysfieldURL:    getenv("SYSFIELD_GATEWAY_SYSFIELD_URL", "http://sysfield-match:39880"),
		lokiURL:        getenv("SYSFIELD_GATEWAY_LOKI_URL", "http://loki:3100"),
		grafanaURL:     getenv("SYSFIELD_GATEWAY_GRAFANA_URL", "http://grafana:3000"),
		archiveRoot:    getenv("SYSFIELD_GATEWAY_ARCHIVE_ROOT", "/var/lib/sysfield/campaigns"),
		authMode:       authMode,
		authOrigin:     getenv("SYSFIELD_AUTH_ORIGIN", getenv("SYSFIELD_PUBLIC_URL", "http://127.0.0.1:39888")),
	}
	origin, err := url.Parse(cfg.authOrigin)
	if err != nil || (origin.Scheme != "http" && origin.Scheme != "https") || origin.Host == "" || origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
		return config{}, errors.New("SYSFIELD_AUTH_ORIGIN must be an http(s) origin without path or credentials")
	}
	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

package main

import (
	"errors"
	"os"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationlink"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/configenv"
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
	masterKey      []byte
	cursorKey      []byte // signs export and page cursors; derived from SYSFIELD_MASTER_KEY, stable across restarts
	// Worker hosts that hold their own archives; empty in the single-host layout.
	observationWorkers []observationlink.Worker
}

func loadConfig() (config, error) {
	authMode := os.Getenv("SYSFIELD_AUTH_MODE")
	if authMode != "oidc" && authMode != "local" {
		return config{}, errors.New("SYSFIELD_AUTH_MODE must be oidc or local")
	}
	masterKey := []byte(os.Getenv("SYSFIELD_MASTER_KEY"))
	cursorKey, err := deriveCursorKey(masterKey)
	if err != nil {
		return config{}, err
	}
	cfg := config{
		masterKey:      masterKey,
		cursorKey:      cursorKey,
		compressedRoot: os.Getenv("SYSFIELD_OBS_COMPRESSED_ROOT"),
		listenAddr:     getenv("SYSFIELD_GATEWAY_LISTEN_ADDR", "127.0.0.1:39882"),
		databaseURL:    getenv("SYSFIELD_DATABASE_URL", "postgres://sysfield:sysfield@localhost:5432/sysfield?sslmode=disable"),
		sysfieldURL:    getenv("SYSFIELD_GATEWAY_SYSFIELD_URL", "http://sysfield-match:39880"),
		lokiURL:        getenv("SYSFIELD_GATEWAY_LOKI_URL", "http://loki:3100"),
		grafanaURL:     getenv("SYSFIELD_GATEWAY_GRAFANA_URL", "http://grafana:3000"),
		archiveRoot:    getenv("SYSFIELD_GATEWAY_ARCHIVE_ROOT", "/var/lib/sysfield/campaigns"),
		authMode:       authMode,
		authOrigin:     os.Getenv("SYSFIELD_AUTH_ORIGIN"),
	}
	if err := configenv.ValidateOrigin(cfg.authOrigin); err != nil {
		return config{}, err
	}
	workers, err := observationlink.ParseWorkers(os.Getenv("SYSFIELD_OBSERVATION_WORKERS_JSON"))
	if err != nil {
		return config{}, err
	}
	cfg.observationWorkers = workers
	return cfg, nil
}

func getenv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

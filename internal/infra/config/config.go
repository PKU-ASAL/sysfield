package config

import (
	"fmt"
	"net/url"
	"os"
	"strconv"
	"time"
)

type Config struct {
	DatabaseURL       string
	SysboxURL         string
	SysboxAgentID     string
	ListenAddress     string
	Mode              string
	HTTPTimeout       time.Duration
	WorkerConcurrency int
	ArtifactDirectory string
}

func Load(modeOverride string) (Config, error) {
	cfg := Config{
		DatabaseURL: os.Getenv("CYBERFIELD_DATABASE_URL"), SysboxURL: os.Getenv("CYBERFIELD_SYSBOX_URL"),
		SysboxAgentID: os.Getenv("CYBERFIELD_SYSBOX_AGENT_ID"), ListenAddress: envOr("CYBERFIELD_LISTEN_ADDRESS", "127.0.0.1:9880"),
		Mode: envOr("CYBERFIELD_MODE", "all"), HTTPTimeout: 30 * time.Second, WorkerConcurrency: 4, ArtifactDirectory: envOr("CYBERFIELD_ARTIFACT_DIRECTORY", "./data/artifacts"),
	}
	if modeOverride != "" {
		cfg.Mode = modeOverride
	}
	if cfg.DatabaseURL == "" {
		return Config{}, fmt.Errorf("CYBERFIELD_DATABASE_URL is required")
	}
	if cfg.ArtifactDirectory == "" {
		return Config{}, fmt.Errorf("CYBERFIELD_ARTIFACT_DIRECTORY is required")
	}
	var err error
	if raw := os.Getenv("CYBERFIELD_HTTP_TIMEOUT"); raw != "" {
		cfg.HTTPTimeout, err = time.ParseDuration(raw)
		if err != nil || cfg.HTTPTimeout <= 0 {
			return Config{}, fmt.Errorf("CYBERFIELD_HTTP_TIMEOUT must be positive")
		}
	}
	if raw := os.Getenv("CYBERFIELD_WORKER_CONCURRENCY"); raw != "" {
		cfg.WorkerConcurrency, err = strconv.Atoi(raw)
		if err != nil || cfg.WorkerConcurrency <= 0 {
			return Config{}, fmt.Errorf("CYBERFIELD_WORKER_CONCURRENCY must be positive")
		}
	}
	if cfg.Mode != "api" && cfg.Mode != "worker" && cfg.Mode != "all" {
		return Config{}, fmt.Errorf("CYBERFIELD_MODE must be api, worker, or all")
	}
	if cfg.Mode != "api" {
		parsed, parseErr := url.Parse(cfg.SysboxURL)
		if parseErr != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return Config{}, fmt.Errorf("CYBERFIELD_SYSBOX_URL must be an HTTP(S) URL")
		}
	}
	return cfg, nil
}

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

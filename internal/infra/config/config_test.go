package config

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_SYSBOX_URL", "http://sysbox:8080")
	cfg, err := Load("")
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1:9880", cfg.ListenAddress)
	require.Equal(t, "all", cfg.Mode)
	require.Equal(t, 30*time.Second, cfg.HTTPTimeout)
	require.Equal(t, 4, cfg.WorkerConcurrency)
}

func TestAPIModeDoesNotRequireSysbox(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_SYSBOX_URL", "")
	t.Setenv("CYBERFIELD_MODE", "api")
	_, err := Load("api")
	require.NoError(t, err)
}

func TestLoadValidatesRequiredAndUnsafeValues(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "")
	t.Setenv("CYBERFIELD_SYSBOX_URL", "http://sysbox:8080")
	_, err := Load("")
	require.ErrorContains(t, err, "CYBERFIELD_DATABASE_URL")

	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_SYSBOX_URL", "file:///tmp/sysbox")
	_, err = Load("")
	require.ErrorContains(t, err, "HTTP")

	t.Setenv("CYBERFIELD_SYSBOX_URL", "http://sysbox:8080")
	t.Setenv("CYBERFIELD_WORKER_CONCURRENCY", "0")
	_, err = Load("")
	require.ErrorContains(t, err, "positive")
}

func TestModeOverridePrecedesModeSpecificValidation(t *testing.T) {
	t.Setenv("CYBERFIELD_DATABASE_URL", "postgres://localhost/cyberfield")
	t.Setenv("CYBERFIELD_SYSBOX_URL", "")
	t.Setenv("CYBERFIELD_MODE", "all")
	cfg, err := Load("api")
	require.NoError(t, err)
	require.Equal(t, "api", cfg.Mode)
	_, err = Load("worker")
	require.ErrorContains(t, err, "CYBERFIELD_SYSBOX_URL")
}

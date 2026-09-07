package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadConfigDefaults(t *testing.T) {
	t.Setenv("CYBERFIELD_WG_PRIVATE_KEY", "")
	t.Setenv("CYBERFIELD_WG_LISTEN_ADDR", "")
	t.Setenv("CYBERFIELD_WG_ENDPOINT", "")

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, "", cfg.privateKeyHex)
	require.Equal(t, ":39881", cfg.listenAddr)
	require.Equal(t, "127.0.0.1:39820", cfg.endpoint)
	require.Equal(t, uint16(39820), cfg.wgPort)
}

func TestLoadConfigFromEnv(t *testing.T) {
	t.Setenv("CYBERFIELD_WG_PRIVATE_KEY", "aa")
	t.Setenv("CYBERFIELD_WG_LISTEN_ADDR", "127.0.0.1:9999")
	t.Setenv("CYBERFIELD_WG_ENDPOINT", "wg.example.com:51821")

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, "aa", cfg.privateKeyHex)
	require.Equal(t, "127.0.0.1:9999", cfg.listenAddr)
	require.Equal(t, "wg.example.com:51821", cfg.endpoint)
	require.Equal(t, uint16(51821), cfg.wgPort)
}

func TestLoadConfigRejectsEndpointWithoutPort(t *testing.T) {
	t.Setenv("CYBERFIELD_WG_ENDPOINT", "wg.example.com")

	_, err := loadConfig()
	require.Error(t, err)
}

func TestLoadConfigRejectsBadPort(t *testing.T) {
	t.Setenv("CYBERFIELD_WG_ENDPOINT", "wg.example.com:notaport")

	_, err := loadConfig()
	require.Error(t, err)
}

func TestLoadConfigRejectsEmptyHost(t *testing.T) {
	t.Setenv("CYBERFIELD_WG_ENDPOINT", ":39820")

	_, err := loadConfig()
	require.Error(t, err)
}

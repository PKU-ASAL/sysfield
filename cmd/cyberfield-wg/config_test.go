package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadConfigDefaults(t *testing.T) {
	t.Setenv("CYBERFIELD_WG_CONTROL_TOKEN", testControlToken)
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
	t.Setenv("CYBERFIELD_WG_CONTROL_TOKEN", testControlToken)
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
	t.Setenv("CYBERFIELD_WG_CONTROL_TOKEN", testControlToken)
	t.Setenv("CYBERFIELD_WG_ENDPOINT", "wg.example.com")

	_, err := loadConfig()
	require.Error(t, err)
}

func TestLoadConfigRejectsBadPort(t *testing.T) {
	t.Setenv("CYBERFIELD_WG_CONTROL_TOKEN", testControlToken)
	t.Setenv("CYBERFIELD_WG_ENDPOINT", "wg.example.com:notaport")

	_, err := loadConfig()
	require.Error(t, err)
}

func TestLoadConfigRejectsEmptyHost(t *testing.T) {
	t.Setenv("CYBERFIELD_WG_CONTROL_TOKEN", testControlToken)
	t.Setenv("CYBERFIELD_WG_ENDPOINT", ":39820")

	_, err := loadConfig()
	require.Error(t, err)
}

func TestParseForwardPolicy(t *testing.T) {
	for name, tc := range map[string]struct {
		in      string
		want    forwardPolicy
		wantErr bool
	}{
		"empty defaults to auto": {"", forwardAuto, false},
		"auto":                   {"auto", forwardAuto, false},
		"docker-user":            {"docker-user", forwardDockerUser, false},
		"forward":                {"forward", forwardChain, false},
		"none":                   {"none", forwardNone, false},
		"unknown":                {"bogus", "", true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseForwardPolicy(tc.in)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestLoadConfigForwardPolicy(t *testing.T) {
	t.Setenv("CYBERFIELD_WG_CONTROL_TOKEN", testControlToken)
	t.Setenv("CYBERFIELD_WG_ENDPOINT", "")

	t.Run("default is auto", func(t *testing.T) {
		t.Setenv("CYBERFIELD_WG_FORWARD_POLICY", "")
		cfg, err := loadConfig()
		require.NoError(t, err)
		require.Equal(t, forwardAuto, cfg.forwardPolicy)
	})

	t.Run("explicit none", func(t *testing.T) {
		t.Setenv("CYBERFIELD_WG_FORWARD_POLICY", "none")
		cfg, err := loadConfig()
		require.NoError(t, err)
		require.Equal(t, forwardNone, cfg.forwardPolicy)
	})

	t.Run("unknown value rejected", func(t *testing.T) {
		t.Setenv("CYBERFIELD_WG_FORWARD_POLICY", "bogus")
		_, err := loadConfig()
		require.Error(t, err)
	})
}

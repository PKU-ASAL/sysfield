package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// testPrivateKey is a fixed 64-hex-char data-plane identity, so the cases below
// that are not about identity configuration do not have to restate one.
var testPrivateKey = strings.Repeat("ab", 32)

func TestLoadConfigDefaults(t *testing.T) {
	t.Setenv("SYSFIELD_WG_CONTROL_TOKEN", testControlToken)
	t.Setenv("SYSFIELD_WG_PRIVATE_KEY", testPrivateKey)
	t.Setenv("SYSFIELD_WG_LISTEN_ADDR", "")
	t.Setenv("SYSFIELD_WG_ENDPOINT", "")

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, testPrivateKey, cfg.privateKeyHex)
	require.Equal(t, ":39881", cfg.listenAddr)
	require.Equal(t, "127.0.0.1:39820", cfg.endpoint)
	require.Equal(t, uint16(39820), cfg.wgPort)
}

// A data plane that mints a fresh identity on startup invalidates every config
// it already handed out: the server public key those configs pin changes, so the
// handshake fails and replayed peers cannot bring anyone back. An ephemeral
// identity is therefore opt-in, not a silent default.
func TestLoadConfigRequiresStableIdentity(t *testing.T) {
	t.Setenv("SYSFIELD_WG_CONTROL_TOKEN", testControlToken)
	t.Setenv("SYSFIELD_WG_ENDPOINT", "")
	t.Setenv("SYSFIELD_WG_PRIVATE_KEY", "")
	t.Setenv(allowEphemeralIdentityEnv, "")

	_, err := loadConfig()
	require.ErrorContains(t, err, "SYSFIELD_WG_PRIVATE_KEY")

	t.Setenv(allowEphemeralIdentityEnv, "true")
	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Empty(t, cfg.privateKeyHex, "the opt-in is what permits generating one at startup")

	for _, value := range []string{"false", "1", "yes", "TRUE", "bogus"} {
		t.Setenv(allowEphemeralIdentityEnv, value)
		if value == "false" {
			_, err = loadConfig()
			require.ErrorContains(t, err, "SYSFIELD_WG_PRIVATE_KEY", "false is not an opt-in")
			continue
		}
		_, err = loadConfig()
		require.Error(t, err, "an unrecognised opt-in value must not be read as permission")
	}
}

func TestLoadConfigFromEnv(t *testing.T) {
	t.Setenv("SYSFIELD_WG_CONTROL_TOKEN", testControlToken)
	t.Setenv("SYSFIELD_WG_PRIVATE_KEY", "aa")
	t.Setenv("SYSFIELD_WG_LISTEN_ADDR", "127.0.0.1:9999")
	t.Setenv("SYSFIELD_WG_ENDPOINT", "wg.example.com:51821")

	cfg, err := loadConfig()
	require.NoError(t, err)
	require.Equal(t, "aa", cfg.privateKeyHex)
	require.Equal(t, "127.0.0.1:9999", cfg.listenAddr)
	require.Equal(t, "wg.example.com:51821", cfg.endpoint)
	require.Equal(t, uint16(51821), cfg.wgPort)
}

func TestLoadConfigRejectsEndpointWithoutPort(t *testing.T) {
	t.Setenv("SYSFIELD_WG_CONTROL_TOKEN", testControlToken)
	t.Setenv("SYSFIELD_WG_PRIVATE_KEY", testPrivateKey)
	t.Setenv("SYSFIELD_WG_ENDPOINT", "wg.example.com")

	_, err := loadConfig()
	require.Error(t, err)
}

func TestLoadConfigRejectsBadPort(t *testing.T) {
	t.Setenv("SYSFIELD_WG_CONTROL_TOKEN", testControlToken)
	t.Setenv("SYSFIELD_WG_PRIVATE_KEY", testPrivateKey)
	t.Setenv("SYSFIELD_WG_ENDPOINT", "wg.example.com:notaport")

	_, err := loadConfig()
	require.Error(t, err)
}

func TestLoadConfigRejectsEmptyHost(t *testing.T) {
	t.Setenv("SYSFIELD_WG_CONTROL_TOKEN", testControlToken)
	t.Setenv("SYSFIELD_WG_PRIVATE_KEY", testPrivateKey)
	t.Setenv("SYSFIELD_WG_ENDPOINT", ":39820")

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
	t.Setenv("SYSFIELD_WG_CONTROL_TOKEN", testControlToken)
	t.Setenv("SYSFIELD_WG_PRIVATE_KEY", testPrivateKey)
	t.Setenv("SYSFIELD_WG_ENDPOINT", "")

	t.Run("default is auto", func(t *testing.T) {
		t.Setenv("SYSFIELD_WG_FORWARD_POLICY", "")
		cfg, err := loadConfig()
		require.NoError(t, err)
		require.Equal(t, forwardAuto, cfg.forwardPolicy)
	})

	t.Run("explicit none", func(t *testing.T) {
		t.Setenv("SYSFIELD_WG_FORWARD_POLICY", "none")
		cfg, err := loadConfig()
		require.NoError(t, err)
		require.Equal(t, forwardNone, cfg.forwardPolicy)
	})

	t.Run("unknown value rejected", func(t *testing.T) {
		t.Setenv("SYSFIELD_WG_FORWARD_POLICY", "bogus")
		_, err := loadConfig()
		require.Error(t, err)
	})
}

func TestParseTUNName(t *testing.T) {
	for name, tc := range map[string]struct {
		in      string
		want    string
		wantErr bool
	}{
		"empty keeps the historical default": {"", defaultTUNName, false},
		"explicit name":                      {"sfwg0", "sfwg0", false},
		"dots and digits":                    {"wg-lab01.2", "wg-lab01.2", false},
		"fifteen characters":                 {"abcdefghijklmno", "abcdefghijklmno", false},
		"too long for IFNAMSIZ":              {"abcdefghijklmnop", "", true},
		"leading separator":                  {"-wg0", "", true},
		"slash":                              {"wg/0", "", true},
		"space":                              {"wg 0", "", true},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := parseTUNName(tc.in)
			if tc.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestLoadConfigTUNName(t *testing.T) {
	t.Setenv("SYSFIELD_WG_CONTROL_TOKEN", testControlToken)
	t.Setenv("SYSFIELD_WG_PRIVATE_KEY", testPrivateKey)
	t.Setenv("SYSFIELD_WG_ENDPOINT", "")

	t.Run("default is cfwg0", func(t *testing.T) {
		t.Setenv("SYSFIELD_WG_TUN_NAME", "")
		cfg, err := loadConfig()
		require.NoError(t, err)
		require.Equal(t, "cfwg0", cfg.tunName)
	})

	t.Run("deployment can avoid an occupied name", func(t *testing.T) {
		t.Setenv("SYSFIELD_WG_TUN_NAME", "sfwg0")
		cfg, err := loadConfig()
		require.NoError(t, err)
		require.Equal(t, "sfwg0", cfg.tunName)
	})

	t.Run("invalid name is rejected at startup", func(t *testing.T) {
		t.Setenv("SYSFIELD_WG_TUN_NAME", "not a name")
		_, err := loadConfig()
		require.Error(t, err)
	})
}

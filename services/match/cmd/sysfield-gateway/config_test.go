package main

import (
	"strings"
	"testing"
)

// useMasterKey gives loadConfig the master key it now requires.
func useMasterKey(t *testing.T) { t.Helper(); t.Setenv("SYSFIELD_MASTER_KEY", strings.Repeat("m", 32)) }

func TestGatewayUsesDeploymentAuthenticationMode(t *testing.T) {
	useMasterKey(t)
	t.Setenv("SYSFIELD_AUTH_MODE", "local")
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "https://field.example")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.authMode != "local" {
		t.Fatalf("auth mode = %q", cfg.authMode)
	}
	t.Setenv("SYSFIELD_AUTH_MODE", "invalid")
	if _, err := loadConfig(); err == nil {
		t.Fatal("accepted invalid authentication mode")
	}
}

func TestGatewayRequiresExactTrustedBrowserOrigin(t *testing.T) {
	useMasterKey(t)
	t.Setenv("SYSFIELD_AUTH_MODE", "local")
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "https://field.example")
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "https://field.example:8443")
	cfg, err := loadConfig()
	if err != nil || cfg.authOrigin != "https://field.example:8443" {
		t.Fatalf("origin config: %v", err)
	}
	for _, bad := range []string{"https://evil.test/path", "https://u:p@example.test", "https://example.test?query=1", "ftp://example.test"} {
		t.Setenv("SYSFIELD_AUTH_ORIGIN", bad)
		if _, err = loadConfig(); err == nil {
			t.Fatal("accepted non-origin value")
		}
	}
}

func TestGatewayRequiresPublicOrigin(t *testing.T) {
	useMasterKey(t)
	t.Setenv("SYSFIELD_AUTH_MODE", "oidc")
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "")
	if _, err := loadConfig(); err == nil {
		t.Fatal("missing public origin accepted")
	}
}

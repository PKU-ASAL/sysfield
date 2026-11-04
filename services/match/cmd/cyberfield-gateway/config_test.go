package main

import "testing"

func TestGatewayUsesDeploymentAuthenticationMode(t *testing.T) {
	t.Setenv("CYBERFIELD_AUTH_MODE", "local")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.authMode != "local" {
		t.Fatalf("auth mode = %q", cfg.authMode)
	}
	t.Setenv("CYBERFIELD_AUTH_MODE", "invalid")
	if _, err := loadConfig(); err == nil {
		t.Fatal("accepted invalid authentication mode")
	}
}

func TestGatewayRequiresExactTrustedBrowserOrigin(t *testing.T) {
	t.Setenv("CYBERFIELD_AUTH_MODE", "local")
	t.Setenv("CYBERFIELD_AUTH_ORIGIN", "https://field.example:8443")
	cfg, err := loadConfig()
	if err != nil || cfg.authOrigin != "https://field.example:8443" {
		t.Fatalf("origin config: %v", err)
	}
	for _, bad := range []string{"https://evil.test/path", "https://u:p@example.test", "https://example.test?query=1", "ftp://example.test"} {
		t.Setenv("CYBERFIELD_AUTH_ORIGIN", bad)
		if _, err = loadConfig(); err == nil {
			t.Fatal("accepted non-origin value")
		}
	}
}

func TestGrafanaOriginFallsBackToPublicURL(t *testing.T) {
	t.Setenv("CYBERFIELD_AUTH_MODE", "oidc")
	t.Setenv("CYBERFIELD_AUTH_ORIGIN", "")
	t.Setenv("CYBERFIELD_PUBLIC_URL", "https://field.example:8443")
	cfg, err := loadConfig()
	if err != nil || cfg.authOrigin != "https://field.example:8443" {
		t.Fatalf("public origin fallback unavailable: %v", err)
	}
}

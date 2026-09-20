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

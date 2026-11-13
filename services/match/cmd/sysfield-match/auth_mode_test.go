package main

import (
	"strings"
	"testing"
)

func TestLocalRegistrationConfig(t *testing.T) {
	t.Setenv("SYSFIELD_AUTH_MODE", "local")
	t.Setenv("LOCAL_ADMIN_USERNAME", "admin")
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "https://field.example.test")
	t.Setenv("OAUTH_CLIENT_ID", "")
	for _, tc := range []struct {
		value   string
		want    bool
		invalid bool
	}{
		{"", false, false}, {"true", true, false}, {"false", false, false}, {"disabled", false, true},
	} {
		t.Setenv("SYSFIELD_LOCAL_REGISTRATION_ENABLED", tc.value)
		cfg, err := loadConfig()
		if tc.invalid {
			if err == nil {
				t.Fatal("invalid registration config accepted")
			}
			continue
		}
		if err != nil || cfg.localRegistrationEnabled != tc.want {
			t.Fatalf("value=%q enabled=%v err=%v", tc.value, cfg.localRegistrationEnabled, err)
		}
	}
}

func TestParseAuthModeRequiresExplicitChoice(t *testing.T) {
	for _, mode := range []string{"", "auto", "LOCAL"} {
		if _, err := parseAuthMode(mode); err == nil {
			t.Fatalf("accepted unsafe mode %q", mode)
		}
	}
	for _, mode := range []string{"oidc", "local"} {
		if got, err := parseAuthMode(mode); err != nil || got != mode {
			t.Fatalf("parse %q = %q, %v", mode, got, err)
		}
	}
}

func TestResetPasswordReadsOnlyStandardInput(t *testing.T) {
	password, err := readResetPassword(strings.NewReader("a-long-new-password\n"))
	if err != nil || password != "a-long-new-password" {
		t.Fatalf("password read: %q %v", password, err)
	}
	if _, err = readResetPassword(strings.NewReader(strings.Repeat("x", 1025))); err == nil {
		t.Fatal("accepted oversized password")
	}
}

func TestLocalConfigRequiresOriginAndNoOIDCClient(t *testing.T) {
	t.Setenv("SYSFIELD_AUTH_MODE", "local")
	t.Setenv("LOCAL_ADMIN_USERNAME", "admin")
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "https://field.example.test")
	t.Setenv("OAUTH_CLIENT_ID", "")
	cfg, err := loadConfig()
	if err != nil || cfg.authMode != "local" {
		t.Fatalf("local mode: %+v %v", cfg, err)
	}
	t.Setenv("OAUTH_CLIENT_ID", "oidc-client")
	if _, err := loadConfig(); err == nil {
		t.Fatal("local mode accepted OIDC client")
	}
	t.Setenv("OAUTH_CLIENT_ID", "")
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "http://field.example.test")
	if _, err := loadConfig(); err == nil {
		t.Fatal("local password login accepted non-loopback HTTP")
	}
}

func TestOIDCCallbackUsesPublicOrigin(t *testing.T) {
	t.Setenv("SYSFIELD_AUTH_MODE", "oidc")
	t.Setenv("OAUTH_CLIENT_ID", "test-client")
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "https://field.example")
	cfg, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.oauth.RedirectURL != "https://field.example/auth/oauth/callback" {
		t.Fatalf("unexpected callback: %s", cfg.oauth.RedirectURL)
	}
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "")
	if _, err := loadConfig(); err == nil {
		t.Fatal("missing public origin accepted")
	}
}

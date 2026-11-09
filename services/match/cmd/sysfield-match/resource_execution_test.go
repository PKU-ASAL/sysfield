package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWorkerBounds(t *testing.T) {
	for _, n := range []int{1, 2, 64} {
		if err := validateReconcileWorkers(n); err != nil {
			t.Fatal(err)
		}
	}
	for _, n := range []int{0, 65} {
		if err := validateReconcileWorkers(n); err == nil {
			t.Fatalf("workers=%d accepted", n)
		}
	}
}

type capabilityProbe struct {
	calls int
	err   error
}

func (p *capabilityProbe) CheckRuntimeCapabilities(context.Context) error { p.calls++; return p.err }
func TestRuntimeAdmissionRequiresCapabilities(t *testing.T) {
	p := &capabilityProbe{err: errors.New("HTTP 404")}
	if err := verifyRuntimeAdmission(t.Context(), p); err == nil || p.calls != 1 {
		t.Fatal("capability refusal bypassed")
	}
	p.err = nil
	if err := verifyRuntimeAdmission(t.Context(), p); err != nil {
		t.Fatal(err)
	}
}
func TestWorkerConfiguration(t *testing.T) {
	t.Setenv("SYSFIELD_AUTH_MODE", "oidc")
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "https://field.example")
	t.Setenv("OAUTH_CLIENT_ID", "test-client")
	t.Setenv("SYSFIELD_RECONCILE_WORKERS", "4")
	c, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.reconcileWorkers != 4 {
		t.Fatal("mode configuration not retained")
	}
	t.Setenv("SYSFIELD_RECONCILE_WORKERS", "65")
	if _, err = loadConfig(); err == nil {
		t.Fatal("unbounded worker count accepted")
	}
}

func TestStartupChecksCapabilitiesBeforeDatabase(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	defer server.Close()
	t.Setenv("SYSFIELD_AUTH_MODE", "oidc")
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "https://field.example")
	t.Setenv("OAUTH_CLIENT_ID", "test-client")
	t.Setenv("SYSFIELD_RECONCILE_WORKERS", "2")
	t.Setenv("SYSFIELD_SYSBOX_URL", server.URL)
	t.Setenv("SYSFIELD_DATABASE_URL", "://not-a-database-url")
	t.Setenv("SYSFIELD_MASTER_KEY", "test-only-master-key-0123456789abcdef")
	t.Setenv("SYSFIELD_WG_CONTROL_TOKEN", "test-only-control-token-0123456789")
	err := run()
	if err == nil || !strings.Contains(err.Error(), "capability admission failed") {
		t.Fatalf("database reached before capability refusal: %v", err)
	}
}

func TestDefaultStartupRequiresRuntimeCapabilities(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	defer server.Close()
	t.Setenv("SYSFIELD_AUTH_MODE", "oidc")
	t.Setenv("SYSFIELD_AUTH_ORIGIN", "https://field.example")
	t.Setenv("OAUTH_CLIENT_ID", "test-client")
	t.Setenv("SYSFIELD_RESOURCE_EXECUTION", "")
	t.Setenv("SYSFIELD_RECONCILE_WORKERS", "1")
	t.Setenv("SYSFIELD_SYSBOX_URL", server.URL)
	t.Setenv("SYSFIELD_DATABASE_URL", "://not-a-database-url")
	t.Setenv("SYSFIELD_MASTER_KEY", "test-only-master-key-0123456789abcdef")
	t.Setenv("SYSFIELD_WG_CONTROL_TOKEN", "test-only-control-token-0123456789")
	err := run()
	if err == nil || !strings.Contains(err.Error(), "capability admission failed") {
		t.Fatalf("default startup bypassed capability admission: %v", err)
	}
}

func TestRetiredExecutionModeIsRejected(t *testing.T) {
	localEnvConfig(t)
	for _, value := range []string{"legacy", "enabled", "typo"} {
		t.Setenv("SYSFIELD_RESOURCE_EXECUTION", value)
		_, err := loadConfig()
		if err == nil || !strings.Contains(err.Error(), "remove SYSFIELD_RESOURCE_EXECUTION") {
			t.Fatalf("obsolete mode %q accepted: %v", value, err)
		}
	}
}

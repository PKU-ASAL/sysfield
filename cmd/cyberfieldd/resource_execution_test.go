package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResourceExecutionReleaseGate(t *testing.T) {
	for _, mode := range []string{"", "legacy"} {
		if err := validateResourceExecution(mode, 1); err != nil {
			t.Fatal(err)
		}
	}
	if err := validateResourceExecution("enabled", 2); err != nil {
		t.Fatalf("explicit modern config rejected: %v", err)
	}
	for _, workers := range []int{0, 2, 65} {
		if err := validateResourceExecution("legacy", workers); err == nil {
			t.Fatalf("legacy workers=%d accepted", workers)
		}
	}
	if err := validateResourceExecution("typo", 1); err == nil {
		t.Fatal("invalid mode accepted")
	}
}

type pendingRuntimeJournal struct {
	pending bool
	err     error
}

func (j pendingRuntimeJournal) HasUnfinishedRuntimeOperations(context.Context) (bool, error) {
	return j.pending, j.err
}
func TestLegacyRollbackRequiresDrainedRuntimeJournal(t *testing.T) {
	if err := validateLegacyRuntimeState(t.Context(), "legacy", pendingRuntimeJournal{pending: true}); err == nil {
		t.Fatal("pending journal bypassed")
	}
	if err := validateLegacyRuntimeState(t.Context(), "legacy", pendingRuntimeJournal{err: errors.New("database unavailable")}); err == nil {
		t.Fatal("unknown journal treated as empty")
	}
	if err := validateLegacyRuntimeState(t.Context(), "legacy", pendingRuntimeJournal{}); err != nil {
		t.Fatal(err)
	}
	if err := validateLegacyRuntimeState(t.Context(), "enabled", pendingRuntimeJournal{pending: true}); err != nil {
		t.Fatal("modern recovery prevented", err)
	}
}

type capabilityProbe struct {
	calls int
	err   error
}

func (p *capabilityProbe) CheckRuntimeCapabilities(context.Context) error { p.calls++; return p.err }
func TestRuntimeAdmissionRequiresModernCapabilitiesOnly(t *testing.T) {
	p := &capabilityProbe{err: errors.New("HTTP 404")}
	if err := verifyRuntimeAdmission(t.Context(), "legacy", p); err != nil || p.calls != 0 {
		t.Fatal("legacy unexpectedly probed modern capabilities")
	}
	if err := verifyRuntimeAdmission(t.Context(), "enabled", p); err == nil || p.calls != 1 {
		t.Fatal("missing capabilities did not refuse modern startup")
	}
	p.err = nil
	if err := verifyRuntimeAdmission(t.Context(), "enabled", p); err != nil {
		t.Fatal(err)
	}
}
func TestModernModeAndWorkerConfiguration(t *testing.T) {
	t.Setenv("CYBERFIELD_AUTH_MODE", "oidc")
	t.Setenv("OAUTH_CLIENT_ID", "test-client")
	t.Setenv("CYBERFIELD_RESOURCE_EXECUTION", "enabled")
	t.Setenv("CYBERFIELD_RECONCILE_WORKERS", "4")
	c, err := loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if c.resourceExecution != "enabled" || c.reconcileWorkers != 4 {
		t.Fatal("mode configuration not retained")
	}
	t.Setenv("CYBERFIELD_RECONCILE_WORKERS", "65")
	if _, err = loadConfig(); err == nil {
		t.Fatal("unbounded worker count accepted")
	}
}

func TestModernStartupChecksCapabilitiesBeforeDatabase(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }))
	defer server.Close()
	t.Setenv("CYBERFIELD_AUTH_MODE", "oidc")
	t.Setenv("OAUTH_CLIENT_ID", "test-client")
	t.Setenv("CYBERFIELD_RESOURCE_EXECUTION", "enabled")
	t.Setenv("CYBERFIELD_RECONCILE_WORKERS", "2")
	t.Setenv("CYBERFIELD_SYSBOX_URL", server.URL)
	t.Setenv("CYBERFIELD_DATABASE_URL", "://not-a-database-url")
	t.Setenv("CYBERFIELD_MASTER_KEY", "test-only-master-key-0123456789abcdef")
	t.Setenv("CYBERFIELD_WG_CONTROL_TOKEN", "test-only-control-token-0123456789")
	err := run()
	if err == nil || !strings.Contains(err.Error(), "capability admission failed") {
		t.Fatalf("database reached before capability refusal: %v", err)
	}
}

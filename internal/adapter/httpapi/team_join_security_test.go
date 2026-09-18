package httpapi

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTeamJoinRejectsCrossSite(t *testing.T) {
	s := &Server{oauth: &oauthRuntime{origin: "https://example.test"}}
	r := httptest.NewRequest("POST", "https://example.test/auth/team/join", strings.NewReader(`{"token":"abcdefghijklmnopqrst"}`))
	r.Header.Set("Origin", "https://evil.test")
	r.Header.Set("Content-Type", "text/plain")
	w := httptest.NewRecorder()
	s.handleTeamJoin(w, r)
	if w.Code != 403 {
		t.Fatalf("got %d want 403", w.Code)
	}
}

func TestTeamTokenPrefixDoesNotUseLegacyOneShotPath(t *testing.T) {
	// The reusable-token verifier is selected by the cf_team_ prefix; this
	// test protects the routing distinction even when the store is unavailable.
	s := &Server{oauth: &oauthRuntime{origin: "https://example.test"}, enrollment: nil}
	r := httptest.NewRequest("POST", "https://example.test/auth/team/join", strings.NewReader(`{"token":"cf_team_abcdefghijklmnopqrstuvwxyz0123456789"}`))
	r.Header.Set("Origin", "https://example.test")
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.handleTeamJoin(w, r)
	if w.Code != 503 {
		t.Fatalf("got %d", w.Code)
	}
}

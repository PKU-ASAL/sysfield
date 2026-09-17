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

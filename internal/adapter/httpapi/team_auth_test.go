package httpapi

import (
	"net/http/httptest"
	"testing"
)

func TestTeamWritesRequireOriginAndCSRF(t *testing.T) {
	s := &Server{masterKey: []byte("test-key"), oauth: &oauthRuntime{origin: "https://agentfield.example"}}
	for _, tc := range []struct {
		origin, csrf string
		want         bool
	}{
		{"", "", false},
		{"https://evil.example", s.csrfToken("hash"), false},
		{"https://agentfield.example", "wrong", false},
		{"https://agentfield.example", s.csrfToken("hash"), true},
	} {
		r := httptest.NewRequest("POST", "https://agentfield.example/v1/contestant/assignments/a/activate", nil)
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("X-CSRF-Token", tc.csrf)
		if got := s.validTeamWrite(r, "hash"); got != tc.want {
			t.Errorf("origin=%q: got %v want %v", tc.origin, got, tc.want)
		}
	}
}

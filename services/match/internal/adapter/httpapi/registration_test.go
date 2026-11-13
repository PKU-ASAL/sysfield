package httpapi

import (
	"context"
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestDisabledRegistrationRejectsWithoutCallingStore(t *testing.T) {
	for _, mode := range []string{"local", "oidc"} {
		for _, invitation := range []string{"", "valid-platform-invitation"} {
			store := &registrationStub{}
			s := &Server{authMode: mode, origin: "https://example.test", local: store}
			s.WithLocalRegistration(false)
			r := httptest.NewRequest("POST", "/auth/local/register", strings.NewReader(`{"username":"player","password":"long-password-for-test","invitation":"`+invitation+`"}`))
			r.Header.Set("Origin", s.origin)
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			s.handleLocalRegister(w, r)
			if w.Code != 403 || store.calls != 0 || !strings.Contains(w.Body.String(), "registration_disabled") || w.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("mode=%s code=%d calls=%d body=%s", mode, w.Code, store.calls, w.Body.String())
			}
		}
	}
}

func TestSessionReportsRegistrationPolicy(t *testing.T) {
	for _, mode := range []string{"local", "oidc"} {
		for _, enabled := range []bool{true, false} {
			for _, signedIn := range []bool{true, false} {
				store := &localTestStore{saved: browserauth.Session{TokenHash: opaqueHash("session"), Mode: "password", User: browserauth.User{ID: "user", Status: "approved"}, ExpiresAt: time.Now().Add(time.Hour)}}
				s := &Server{authMode: mode, sessions: store}
				s.WithLocalRegistration(enabled)
				r := httptest.NewRequest("GET", "/auth/session", nil)
				if signedIn {
					r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "session"})
				}
				w := httptest.NewRecorder()
				s.handleAuthSession(w, r)
				var body map[string]any
				if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
					t.Fatal(err)
				}
				if w.Code != 200 || body["local_registration_enabled"] != enabled {
					t.Fatalf("mode=%s signedIn=%v body=%s", mode, signedIn, w.Body.String())
				}
			}
		}
	}
}

type registrationStub struct {
	browserauth.LocalCredentials
	calls int
}

func (s *registrationStub) Register(context.Context, string, string, string) (browserauth.User, error) {
	s.calls++
	return browserauth.User{Status: "pending", Role: "contestant"}, nil
}
func (s *registrationStub) IssueRegistrationInvite(context.Context, string, time.Time) (string, error) {
	s.calls++
	return "test-only-invitation", nil
}
func TestRegistrationRequiresSameOriginJSON(t *testing.T) {
	for _, tc := range []struct {
		origin, content string
		want            int
	}{{"https://example.test", "application/json", 201}, {"https://evil.test", "application/json", 403}, {"https://example.test", "text/plain", 415}} {
		store := &registrationStub{}
		s := &Server{origin: "https://example.test", local: store}
		r := httptest.NewRequest("POST", "/auth/local/register", strings.NewReader(`{"username":"player","password":"long-password-for-test"}`))
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Content-Type", tc.content)
		w := httptest.NewRecorder()
		s.handleLocalRegister(w, r)
		if w.Code != tc.want {
			t.Fatalf("got=%d want=%d", w.Code, tc.want)
		}
		if tc.want != 201 && store.calls != 0 {
			t.Fatal("rejected registration reached store")
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("registration response must not be cached")
		}
	}
}
func TestInviteRequiresApprovedAdminAndCSRF(t *testing.T) {
	for _, tc := range []struct {
		role, status string
		csrf         bool
		want         int
	}{{"admin", "approved", true, 201}, {"contestant", "approved", true, 403}, {"admin", "suspended", true, 403}, {"admin", "approved", false, 403}} {
		store := &registrationStub{}
		sessions := &localTestStore{saved: browserauth.Session{TokenHash: opaqueHash("session"), Mode: "local", User: browserauth.User{ID: "actor", Role: tc.role, Status: tc.status}}}
		s := &Server{origin: "https://example.test", local: store, sessions: sessions, authMode: "local", masterKey: []byte(strings.Repeat("k", 32))}
		r := httptest.NewRequest("POST", "/v1/platform/registration-invitations", nil)
		r.Header.Set("Origin", s.origin)
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "session"})
		if tc.csrf {
			r.Header.Set("X-CSRF-Token", s.csrfToken(sessions.saved.TokenHash))
		}
		w := httptest.NewRecorder()
		s.handleIssueRegistrationInvite(w, r)
		if w.Code != tc.want {
			t.Fatalf("role=%s status=%s csrf=%v got=%d want=%d", tc.role, tc.status, tc.csrf, w.Code, tc.want)
		}
		if tc.want != 201 && store.calls != 0 {
			t.Fatal("unauthorized invitation issued")
		}
	}
}

type ordinaryCredentials struct{ browserauth.LocalCredentials }

func (ordinaryCredentials) Login(context.Context, string, string) (browserauth.User, error) {
	return browserauth.User{ID: "ordinary", Name: "player", Role: "contestant", Status: "approved", PasswordAccount: true}, nil
}
func TestOrdinaryPasswordLoginWorksWithEitherProvider(t *testing.T) {
	for _, mode := range []string{"local", "oidc"} {
		sessions := &localTestStore{}
		s := &Server{authMode: mode, origin: "https://example.test", sessions: sessions, local: ordinaryCredentials{}}
		r := httptest.NewRequest("POST", "/auth/local/login", strings.NewReader(`{"username":"player","password":"long-password-for-test"}`))
		r.Header.Set("Origin", s.origin)
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.handleLocalLogin(w, r)
		if w.Code != 200 || sessions.saved.Mode != "password" || !strings.Contains(w.Body.String(), "/auth/continue") {
			t.Fatalf("mode=%s status=%d saved=%s body=%s", mode, w.Code, sessions.saved.Mode, w.Body.String())
		}
	}
}
func TestOIDCSessionCannotChangeLocalPassword(t *testing.T) {
	sessions := &localTestStore{saved: browserauth.Session{TokenHash: opaqueHash("session"), Mode: "oidc", User: browserauth.User{ID: "oidc-user", Name: "player", Role: "super_admin", Status: "approved"}}}
	s := &Server{authMode: "oidc", origin: "https://example.test", sessions: sessions, local: ordinaryCredentials{}, masterKey: []byte(strings.Repeat("k", 32))}
	r := httptest.NewRequest("POST", "/auth/local/password", strings.NewReader(`{"current_password":"old","new_password":"new-long-password"}`))
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "session"})
	r.Header.Set("Origin", s.origin)
	r.Header.Set("X-CSRF-Token", s.csrfToken(sessions.saved.TokenHash))
	w := httptest.NewRecorder()
	s.handleLocalPasswordChange(w, r)
	if w.Code != 403 {
		t.Fatalf("got %d want 403", w.Code)
	}
}

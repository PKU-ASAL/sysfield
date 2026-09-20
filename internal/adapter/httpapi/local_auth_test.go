package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
)

type localTestStore struct {
	oauthStore
	saved postgres.AuthSession
}

func (s *localTestStore) SaveSession(_ context.Context, a postgres.AuthSession) error {
	s.saved = a
	return nil
}
func (s *localTestStore) Session(_ context.Context, hash string) (postgres.AuthSession, error) {
	if hash != s.saved.TokenHash {
		return postgres.AuthSession{}, postgres.ErrNotFound
	}
	return s.saved, nil
}
func (s *localTestStore) Memberships(context.Context, string) ([]postgres.AuthMembership, error) {
	return nil, nil
}
func (s *localTestStore) DeleteSession(context.Context, string) error {
	s.saved = postgres.AuthSession{}
	return nil
}

type localTestCredentials struct{}

func (localTestCredentials) Login(_ context.Context, username, password string) (postgres.AuthUser, error) {
	if username != "admin" || password != "correct-password" {
		return postgres.AuthUser{}, postgres.ErrNotFound
	}
	return postgres.AuthUser{ID: "local-user-id", Name: "admin", Role: "super_admin"}, nil
}
func (localTestCredentials) ChangePassword(context.Context, string, string, string) error { return nil }

type localBrokenCredentials struct{ localTestCredentials }

func (localBrokenCredentials) ChangePassword(context.Context, string, string, string) error {
	return errors.New("database unavailable")
}

type localRotatingCredentials struct {
	localTestCredentials
	checks int
}

func (s *localRotatingCredentials) Login(ctx context.Context, username, password string) (postgres.AuthUser, error) {
	s.checks++
	if s.checks > 1 {
		return postgres.AuthUser{}, postgres.ErrNotFound
	}
	return s.localTestCredentials.Login(ctx, username, password)
}

func TestLocalLoginRejectsPasswordRotatedWhileCreatingSession(t *testing.T) {
	sessions := &localTestStore{}
	credentials := &localRotatingCredentials{}
	s := New(Dependencies{MasterKey: []byte(strings.Repeat("a", 32))})
	s.WithLocal("https://example.test", sessions, credentials)
	req := httptest.NewRequest("POST", "https://example.test/auth/local/login", strings.NewReader(`{"username":"admin","password":"correct-password"}`))
	req.Header.Set("Origin", "https://example.test")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 401 || sessions.saved.TokenHash != "" || len(w.Result().Cookies()) != 0 {
		t.Fatalf("rotated password produced session: status=%d session=%q cookies=%v", w.Code, sessions.saved.TokenHash, w.Result().Cookies())
	}
}

func TestLocalPasswordChangeReportsStorageFailureAsUnavailable(t *testing.T) {
	sessions := &localTestStore{}
	s := New(Dependencies{MasterKey: []byte(strings.Repeat("a", 32))})
	s.WithLocal("https://example.test", sessions, localBrokenCredentials{})
	sessions.saved = postgres.AuthSession{TokenHash: opaqueHash("raw-session"), User: postgres.AuthUser{ID: "local-user-id", Name: "admin", Role: "super_admin"}, Mode: "local"}
	req := httptest.NewRequest("POST", "https://example.test/auth/local/password", strings.NewReader(`{"current_password":"old","new_password":"valid-new-password"}`))
	req.Header.Set("Origin", "https://example.test")
	req.Header.Set("X-CSRF-Token", s.csrfToken(opaqueHash("raw-session")))
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "raw-session"})
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 503 {
		t.Fatalf("got %d want 503", w.Code)
	}
}

func TestLocalPasswordChangeRequiresSessionOriginAndCSRF(t *testing.T) {
	sessions := &localTestStore{}
	s := New(Dependencies{MasterKey: []byte(strings.Repeat("a", 32))})
	s.WithLocal("https://example.test", sessions, localTestCredentials{})
	for _, tc := range []struct {
		cookie, origin, csrf string
		want                 int
	}{
		{"", "https://example.test", "", 401},
		{"raw-session", "https://evil.test", "", 403},
		{"raw-session", "https://example.test", "wrong", 403},
		{"raw-session", "https://example.test", s.csrfToken(opaqueHash("raw-session")), 204},
	} {
		sessions.saved = postgres.AuthSession{TokenHash: opaqueHash("raw-session"), User: postgres.AuthUser{ID: "local-user-id", Name: "admin", Role: "super_admin"}, Mode: "local"}
		req := httptest.NewRequest("POST", "https://example.test/auth/local/password", strings.NewReader(`{"current_password":"old","new_password":"long-enough-password"}`))
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("X-CSRF-Token", tc.csrf)
		if tc.cookie != "" {
			req.AddCookie(&http.Cookie{Name: sessionCookie, Value: tc.cookie})
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("origin=%q csrf=%q got %d want %d", tc.origin, tc.csrf, w.Code, tc.want)
		}
	}
}

func TestLocalModeCannotInviteOIDCAdministrators(t *testing.T) {
	s := New(Dependencies{})
	s.authMode = "local"
	w := httptest.NewRecorder()
	s.handleInviteAdmin(w, httptest.NewRequest("POST", "/v1/platform/admins", strings.NewReader(`{"student_id":"123"}`)))
	if w.Code != 409 {
		t.Fatalf("got %d want 409", w.Code)
	}
}

func TestLocalLoginUsesModeBoundBrowserSession(t *testing.T) {
	sessions := &localTestStore{}
	s := New(Dependencies{MasterKey: []byte(strings.Repeat("a", 32))})
	s.WithLocal("https://example.test", sessions, localTestCredentials{})
	req := httptest.NewRequest("POST", "https://example.test/auth/local/login", strings.NewReader(`{"username":"admin","password":"correct-password"}`))
	req.Header.Set("Origin", "https://example.test")
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 200 || sessions.saved.Mode != "local" {
		t.Fatalf("local login: status=%d mode=%s body=%s", w.Code, sessions.saved.Mode, w.Body.String())
	}
	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie {
			cookie = c
		}
	}
	if cookie == nil || cookie.Value == "" || !cookie.HttpOnly || !cookie.Secure {
		t.Fatalf("missing secure session cookie: %v", cookie)
	}
	sessionRequest := httptest.NewRequest("GET", "https://example.test/auth/session", nil)
	sessionRequest.AddCookie(cookie)
	sessionResponse := httptest.NewRecorder()
	s.ServeHTTP(sessionResponse, sessionRequest)
	var body struct {
		Mode string             `json:"mode"`
		User *postgres.AuthUser `json:"user"`
	}
	if err := json.Unmarshal(sessionResponse.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Mode != "local" || body.User == nil || body.User.Role != "super_admin" {
		t.Fatalf("session: %s", sessionResponse.Body.String())
	}
	sessions.saved.Mode = "oidc"
	if _, err := s.browserSession(sessionRequest); err == nil {
		t.Fatal("accepted an OIDC session in local mode")
	}
}

func TestLocalLoginRequiresCorrectOriginAndDoesNotRevealAccount(t *testing.T) {
	s := New(Dependencies{MasterKey: []byte(strings.Repeat("a", 32))})
	s.WithLocal("https://example.test", &localTestStore{}, localTestCredentials{})
	for _, tc := range []struct {
		origin, username, password string
		want                       int
	}{
		{"https://evil.test", "admin", "correct-password", 403},
		{"https://example.test", "missing", "wrong", 401},
		{"https://example.test", "admin", "wrong", 401},
	} {
		req := httptest.NewRequest("POST", "https://example.test/auth/local/login", strings.NewReader(`{"username":"`+tc.username+`","password":"`+tc.password+`"}`))
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != tc.want {
			t.Fatalf("%s: got %d body %s", tc.username, w.Code, w.Body.String())
		}
	}
}

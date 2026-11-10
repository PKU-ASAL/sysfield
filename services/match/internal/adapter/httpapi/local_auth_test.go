package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
)

type localTestStore struct {
	browserauth.OAuthStore
	saved browserauth.Session
}

func (s *localTestStore) SaveSession(_ context.Context, a browserauth.Session) error {
	s.saved = a
	return nil
}
func (s *localTestStore) Session(_ context.Context, hash string) (browserauth.Session, error) {
	if hash != s.saved.TokenHash {
		return browserauth.Session{}, query.ErrNotFound
	}
	return s.saved, nil
}
func (s *localTestStore) Memberships(context.Context, string) ([]browserauth.Membership, error) {
	return nil, nil
}
func (s *localTestStore) DeleteSession(context.Context, string) error {
	s.saved = browserauth.Session{}
	return nil
}

type localTestCredentials struct{}

func (localTestCredentials) Login(_ context.Context, username, password string) (browserauth.User, error) {
	if username != "admin" || password != "correct-password" {
		return browserauth.User{}, query.ErrNotFound
	}
	return browserauth.User{ID: "local-user-id", Name: "admin", Role: "super_admin"}, nil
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

func (s *localRotatingCredentials) Login(ctx context.Context, username, password string) (browserauth.User, error) {
	s.checks++
	if s.checks > 1 {
		return browserauth.User{}, query.ErrNotFound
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
	sessions.saved = browserauth.Session{TokenHash: opaqueHash("raw-session"), User: browserauth.User{ID: "local-user-id", Name: "admin", Role: "super_admin"}, Mode: "local"}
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
		sessions.saved = browserauth.Session{TokenHash: opaqueHash("raw-session"), User: browserauth.User{ID: "local-user-id", Name: "admin", Role: "super_admin"}, Mode: "local"}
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
		Mode string            `json:"mode"`
		User *browserauth.User `json:"user"`
	}
	if err := json.Unmarshal(sessionResponse.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Mode != "local" || body.User == nil || body.User.Role != "super_admin" {
		t.Fatalf("session: %s", sessionResponse.Body.String())
	}
	sessions.saved.Mode = "oidc"
	if _, err := s.browserSession(sessionRequest); err != nil {
		t.Fatal("deployment mode invalidated a valid account session")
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

type localWrongPasswordCredentials struct{ localTestCredentials }

func (localWrongPasswordCredentials) ChangePassword(context.Context, string, string, string) error {
	return query.ErrNotFound
}

func TestLocalPasswordChangeWrongPasswordPreservesSession(t *testing.T) {
	sessions := &localTestStore{}
	s := New(Dependencies{MasterKey: []byte(strings.Repeat("a", 32))})
	s.WithLocal("https://example.test", sessions, localWrongPasswordCredentials{})
	sessions.saved = browserauth.Session{TokenHash: opaqueHash("raw-session"), User: browserauth.User{ID: "local-user-id", Name: "admin", Role: "super_admin"}, Mode: "local"}
	req := httptest.NewRequest("POST", "https://example.test/auth/local/password", strings.NewReader(`{"current_password":"wrong","new_password":"valid-new-password"}`))
	req.Header.Set("Origin", "https://example.test")
	req.Header.Set("X-CSRF-Token", s.csrfToken(opaqueHash("raw-session")))
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "raw-session"})
	w := httptest.NewRecorder()
	s.ServeHTTP(w, req)
	if w.Code != 400 || !strings.Contains(w.Body.String(), "当前密码不正确") {
		t.Fatalf("got %d %s", w.Code, w.Body.String())
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatal("password error changed cookies")
	}
	if _, err := s.browserSession(req); err != nil {
		t.Fatalf("lost session: %v", err)
	}
}

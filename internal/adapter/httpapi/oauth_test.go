package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/adapter/uaaa"
	"github.com/stretchr/testify/require"
)

type memoryOAuth struct {
	flows    map[string]postgres.AuthFlow
	sessions map[string]postgres.AuthSession
	members  []postgres.AuthMembership
	user     postgres.AuthUser
	attempts int
}

func (m *memoryOAuth) SaveFlow(_ context.Context, f postgres.AuthFlow) error {
	m.flows[f.StateHash] = f
	return nil
}
func (m *memoryOAuth) ConsumeFlow(_ context.Context, s, b string) (postgres.AuthFlow, error) {
	f, ok := m.flows[s]
	if !ok || f.BrowserHash != b || time.Now().After(f.ExpiresAt) {
		return f, postgres.ErrNotFound
	}
	delete(m.flows, s)
	return f, nil
}
func (m *memoryOAuth) LoginUser(context.Context, string, string, string, string, string, json.RawMessage, string) (postgres.AuthUser, error) {
	return m.user, nil
}
func (m *memoryOAuth) SaveSession(_ context.Context, a postgres.AuthSession) error {
	m.sessions[a.TokenHash] = a
	return nil
}
func (m *memoryOAuth) Session(_ context.Context, h string) (postgres.AuthSession, error) {
	a, ok := m.sessions[h]
	if !ok || time.Now().After(a.ExpiresAt) {
		return a, postgres.ErrNotFound
	}
	a.User.Role = m.user.Role
	return a, nil
}
func (m *memoryOAuth) DeleteSession(_ context.Context, h string) error {
	delete(m.sessions, h)
	return nil
}
func (m *memoryOAuth) Memberships(context.Context, string) ([]postgres.AuthMembership, error) {
	return m.members, nil
}
func (m *memoryOAuth) SelectMembership(_ context.Context, h, c, t string) error {
	a := m.sessions[h]
	for _, member := range m.members {
		if member.CampaignID == c && member.TeamID == t {
			a.CampaignID = c
			a.TeamID = t
			m.sessions[h] = a
			return nil
		}
	}
	return postgres.ErrNotFound
}
func (m *memoryOAuth) FindAccessCampaign(context.Context, string) (string, error) {
	return "", postgres.ErrNotFound
}
func (m *memoryOAuth) AllowJoinAttempt(context.Context, string) (bool, error) {
	m.attempts++
	return m.attempts <= 10, nil
}

type fakeOIDC struct{ exchanges int }

func (f *fakeOIDC) AuthorizationURL(state, nonce, verifier string) string {
	return "https://issuer.example/authorize?state=" + url.QueryEscape(state) + "&nonce=" + nonce
}
func (f *fakeOIDC) Exchange(context.Context, string, string, string) (uaaa.Profile, error) {
	f.exchanges++
	return uaaa.Profile{Subject: "subject", StudentID: "student", Raw: json.RawMessage(`{"sub":"subject"}`)}, nil
}
func oauthServer() (*Server, *memoryOAuth, *fakeOIDC) {
	s := newServer(&fakeStore{}, &fakeObserver{}, nil)
	m := &memoryOAuth{flows: map[string]postgres.AuthFlow{}, sessions: map[string]postgres.AuthSession{}, user: postgres.AuthUser{StudentID: "student", Role: "contestant"}, members: []postgres.AuthMembership{{CampaignID: "l1", TeamID: "t1"}}}
	p := &fakeOIDC{}
	s.oauth = &oauthRuntime{config: uaaa.Config{Issuer: "https://issuer.example"}, provider: p, store: m, origin: "https://agentfield.pku.edu.cn", secure: true}
	return s, m, p
}
func oauthRequest(s *Server, method, path, body string, cookie *http.Cookie, origin, csrf string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if cookie != nil {
		r.AddCookie(cookie)
	}
	r.Header.Set("Origin", origin)
	r.Header.Set("X-CSRF-Token", csrf)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}
func beginOAuth(t *testing.T, s *Server) (string, *http.Cookie) {
	t.Helper()
	w := oauthRequest(s, "GET", "/auth/oauth/login?return_to=%2Fcampaigns%2Fl1%2Fchallenges", "", nil, "", "")
	require.Equal(t, 302, w.Code)
	u, err := url.Parse(w.Header().Get("Location"))
	require.NoError(t, err)
	require.Len(t, w.Result().Cookies(), 1)
	return u.Query().Get("state"), w.Result().Cookies()[0]
}
func completeOAuth(t *testing.T, s *Server) *http.Cookie {
	t.Helper()
	state, cookie := beginOAuth(t, s)
	w := oauthRequest(s, "GET", "/auth/oauth/callback?state="+state+"&code=fixture", "", cookie, "", "")
	require.Equal(t, 303, w.Code)
	require.NotContains(t, w.Header().Get("Location"), "token")
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie {
			return c
		}
	}
	t.Fatal("session not created")
	return nil
}
func TestOAuthBrowserBindingReplayAndCookie(t *testing.T) {
	s, _, p := oauthServer()
	state, cookie := beginOAuth(t, s)
	bad := oauthRequest(s, "GET", "/auth/oauth/callback?state="+state+"&code=fixture", "", &http.Cookie{Name: flowCookie, Value: "other-browser"}, "", "")
	require.Contains(t, bad.Header().Get("Location"), "error=expired")
	require.Zero(t, p.exchanges)
	good := oauthRequest(s, "GET", "/auth/oauth/callback?state="+state+"&code=fixture", "", cookie, "", "")
	require.Contains(t, good.Header().Get("Location"), "return_to=")
	require.Equal(t, 1, p.exchanges)
	for _, c := range good.Result().Cookies() {
		require.True(t, c.HttpOnly)
		require.True(t, c.Secure)
		require.Equal(t, http.SameSiteLaxMode, c.SameSite)
	}
	replay := oauthRequest(s, "GET", "/auth/oauth/callback?state="+state+"&code=fixture", "", cookie, "", "")
	require.Contains(t, replay.Header().Get("Location"), "error=expired")
	require.Equal(t, 1, p.exchanges)
}
func TestOAuthSessionPermissionsCSRFMembershipAndLogout(t *testing.T) {
	s, m, _ := oauthServer()
	cookie := completeOAuth(t, s)
	hash := opaqueHash(cookie.Value)
	csrf := s.csrfToken(hash)
	require.Equal(t, 401, oauthRequest(s, "GET", "/v1/campaigns", "", cookie, "", "").Code)
	require.Equal(t, 403, oauthRequest(s, "POST", "/auth/select", `{"campaign_id":"l1","team_id":"t1"}`, cookie, "https://evil.example", csrf).Code)
	require.Equal(t, 403, oauthRequest(s, "POST", "/auth/select", `{"campaign_id":"l1","team_id":"t1"}`, cookie, s.oauth.origin, "").Code)
	require.Equal(t, 403, oauthRequest(s, "POST", "/auth/select", `{"campaign_id":"l2","team_id":"t1"}`, cookie, s.oauth.origin, csrf).Code)
	require.Equal(t, 200, oauthRequest(s, "POST", "/auth/select", `{"campaign_id":"l1","team_id":"t1"}`, cookie, s.oauth.origin, csrf).Code)
	require.Equal(t, 200, oauthRequest(s, "GET", "/v1/contestant/me", "", cookie, "", "").Code)
	m.members = nil
	require.Equal(t, 401, oauthRequest(s, "GET", "/v1/contestant/me", "", cookie, "", "").Code)
	m.user.Role = "admin"
	require.Equal(t, 200, oauthRequest(s, "GET", "/v1/campaigns", "", cookie, "", "").Code)
	m.user.Role = "contestant"
	require.Equal(t, 401, oauthRequest(s, "GET", "/v1/campaigns", "", cookie, "", "").Code)
	require.Equal(t, 204, oauthRequest(s, "POST", "/auth/logout", "", cookie, s.oauth.origin, csrf).Code)
	require.Empty(t, m.sessions)
	require.Contains(t, oauthRequest(s, "GET", "/auth/session", "", cookie, "", "").Body.String(), `"user":null`)
}
func TestOAuthJoinRequiresSessionAndLimitsAttempts(t *testing.T) {
	s, _, _ := oauthServer()
	require.Equal(t, 401, oauthRequest(s, "POST", "/auth/oauth/join", `{}`, nil, "", "").Code)
	cookie := completeOAuth(t, s)
	csrf := s.csrfToken(opaqueHash(cookie.Value))
	for i := 0; i < 10; i++ {
		require.Equal(t, 400, oauthRequest(s, "POST", "/auth/oauth/join", `{"access_code":"bad"}`, cookie, s.oauth.origin, csrf).Code)
	}
	require.Equal(t, 429, oauthRequest(s, "POST", "/auth/oauth/join", `{"access_code":"bad"}`, cookie, s.oauth.origin, csrf).Code)
}
func TestOAuthRejectsOpenRedirectsAndExpiredFlows(t *testing.T) {
	for _, v := range []string{"https://evil.example", "//evil.example", "/\\evil.example", "javascript:alert(1)", "/auth/oauth/callback"} {
		require.Empty(t, safeReturnTo(v))
	}
	s, m, p := oauthServer()
	state, cookie := beginOAuth(t, s)
	f := m.flows[opaqueHash(state)]
	f.ExpiresAt = time.Now().Add(-time.Minute)
	m.flows[opaqueHash(state)] = f
	w := oauthRequest(s, "GET", "/auth/oauth/callback?state="+state+"&code=fixture", "", cookie, "", "")
	require.Contains(t, w.Header().Get("Location"), "error=expired")
	require.Zero(t, p.exchanges)
}

func TestOAuthSelectProvisionsImportedCaptainAndRetries(t *testing.T) {
	s, m, _ := oauthServer()
	m.members[0].TeamName = "Imported team"
	ctfd := &fakeCTFDSource{ensureCaptainErr: context.DeadlineExceeded}
	s.ctfd = ctfd
	cookie := completeOAuth(t, s)
	csrf := s.csrfToken(opaqueHash(cookie.Value))
	w := oauthRequest(s, "POST", "/auth/select", `{"campaign_id":"l1","team_id":"t1"}`, cookie, s.oauth.origin, csrf)
	require.Equal(t, 502, w.Code)
	require.Empty(t, m.sessions[opaqueHash(cookie.Value)].CampaignID)
	ctfd.ensureCaptainErr = nil
	w = oauthRequest(s, "POST", "/auth/select", `{"campaign_id":"l1","team_id":"t1"}`, cookie, s.oauth.origin, csrf)
	require.Equal(t, 200, w.Code)
	require.Equal(t, "Imported team", ctfd.ensureCaptainGot.teamName)
	require.Equal(t, "l1", ctfd.ensureCaptainGot.campaignID)
}

func TestBrowserEndpointsRejectLegacyCredentials(t *testing.T) {
	s := newServer(&fakeStore{}, &fakeObserver{}, nil)
	for _, path := range []string{"/v1/campaigns", "/v1/contestant/me"} {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer cyberfield.l1.team-a.signature")
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		require.Equal(t, 401, rec.Code)
	}
	for _, path := range []string{"/v1/auth/admin/login", "/v1/admin/tokens"} {
		rec := oauthRequest(s, "POST", path, `{}`, nil, "", "")
		require.Equal(t, 404, rec.Code)
	}
}

package httpapi

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAllAPIRoutesRejectAnonymous(t *testing.T) {
	s := New(Dependencies{})
	for _, path := range []string{"/v1/scenarios", "/v1/assignments/a/access", "/v1/assignments/a", "/v1/verify-flag", "/v1/not-yet-registered"} {
		for _, method := range []string{"GET", "POST", "DELETE"} {
			t.Run(method+path, func(t *testing.T) {
				w := httptest.NewRecorder()
				s.ServeHTTP(w, httptest.NewRequest(method, path, nil))
				if w.Code != 401 {
					t.Fatalf("got %d want 401", w.Code)
				}
			})
		}
	}
}

func TestConfiguredTokenRequiredEvenForWellFormedBearer(t *testing.T) {
	s := New(Dependencies{})
	r := httptest.NewRequest("GET", "/v1/scenarios", nil)
	r.Header.Set("Authorization", "Bearer cf_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("got %d", w.Code)
	}
}

func TestEveryRegisteredAPIRouteIsProtected(t *testing.T) {
	source, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatal(err)
	}
	routes := regexp.MustCompile(`mux.HandleFunc\("(GET|POST|PATCH|DELETE) (/v1/[^" ]+)"`).FindAllStringSubmatch(string(source), -1)
	if len(routes) < 40 {
		t.Fatal("route inventory unexpectedly incomplete")
	}
	s := New(Dependencies{})
	for _, route := range routes {
		path := regexp.MustCompile(`\{[^}]+\}`).ReplaceAllString(route[2], "example")
		t.Run(route[1]+path, func(t *testing.T) {
			w := httptest.NewRecorder()
			s.ServeHTTP(w, httptest.NewRequest(route[1], path, nil))
			if w.Code != 401 {
				t.Fatalf("anonymous route status %d", w.Code)
			}
		})
	}
	public := regexp.MustCompile(`public.HandleFunc\("([^"]+)"`).FindAllStringSubmatch(string(source), -1)
	allowed := map[string]bool{"GET /health": true, "GET /ready": true, "GET /auth/oauth/login": true, "GET /auth/oauth/callback": true, "POST /auth/local/login": true, "POST /auth/local/register": true, "POST /auth/local/password": true, "GET /auth/session": true, "POST /auth/select": true, "POST /auth/logout": true, "POST /auth/oauth/join": true, "POST /auth/team/join": true, "POST /auth/team/invitation": true, "POST /auth/team/activate": true, "GET /v1/archive-exports/{export_id}/artifact": true}
	for _, route := range public {
		if !allowed[route[1]] {
			t.Fatalf("unreviewed public route %s", route[1])
		}
	}
}

func TestServiceScenarioReadPolicy(t *testing.T) {
	s := New(Dependencies{})
	called := false
	handler := s.requireScenario(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(204) })
	p := identity.Principal{Kind: identity.Service, SubjectID: "sampler", TokenID: "t", Scopes: []string{authorization.ScenarioRead}}
	r := httptest.NewRequest("GET", "/v1/scenarios/revision", nil)
	r.SetPathValue("revision_id", "revision")
	r = r.WithContext(authentication.WithPrincipal(r.Context(), p))
	w := httptest.NewRecorder()
	handler(w, r)
	if !called || w.Code != 204 {
		t.Fatalf("service scenario read rejected: %d", w.Code)
	}
}

func TestScenarioRemovalRequiresAdministrator(t *testing.T) {
	s := New(Dependencies{})
	called := false
	handler := s.requireAdmin(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	})

	service := identity.Principal{Kind: identity.Service, SubjectID: "publisher", TokenID: "t", Scopes: []string{authorization.ScenarioPublish}}
	r := httptest.NewRequest(http.MethodDelete, "/v1/scenarios", nil)
	r = r.WithContext(authentication.WithPrincipal(r.Context(), service))
	w := httptest.NewRecorder()
	handler(w, r)
	require.Equal(t, http.StatusForbidden, w.Code)
	require.False(t, called)

	admin := identity.Principal{Kind: identity.User, SubjectID: "admin-id", Role: "admin"}
	r = httptest.NewRequest(http.MethodDelete, "/v1/scenarios", nil)
	r = r.WithContext(authentication.WithPrincipal(r.Context(), admin))
	w = httptest.NewRecorder()
	handler(w, r)
	require.Equal(t, http.StatusNoContent, w.Code)
	require.True(t, called)
}

func TestE2ERunnerMayOperateOnlyE2ECampaignPaths(t *testing.T) {
	s := New(Dependencies{})
	p := identity.Principal{Kind: identity.Service, SubjectID: "e2e-runner", TokenID: "runner", Scopes: []string{authorization.E2ERun}}
	called := false
	handler := s.requireOperator(func(w http.ResponseWriter, _ *http.Request) { called = true; w.WriteHeader(204) })

	allowed := httptest.NewRequest("POST", "/v1/campaigns/e2e-run/open", nil)
	allowed.SetPathValue("campaign_id", "e2e-run")
	allowed = allowed.WithContext(authentication.WithPrincipal(allowed.Context(), p))
	w := httptest.NewRecorder()
	handler(w, allowed)
	if !called || w.Code != 204 {
		t.Fatalf("e2e campaign rejected: called=%v status=%d", called, w.Code)
	}

	called = false
	denied := httptest.NewRequest("POST", "/v1/campaigns/real/open", nil)
	denied.SetPathValue("campaign_id", "real")
	denied = denied.WithContext(authentication.WithPrincipal(denied.Context(), p))
	w = httptest.NewRecorder()
	handler(w, denied)
	if called || w.Code != 403 {
		t.Fatalf("non-e2e campaign accepted: called=%v status=%d", called, w.Code)
	}
}

func TestAmbiguousBrowserIdentityRequiresNewLogin(t *testing.T) {
	s := New(Dependencies{})
	r := httptest.NewRequest("GET", "/auth/session", nil)
	r.AddCookie(&http.Cookie{Name: authentication.UserCookie, Value: "user"})
	r.AddCookie(&http.Cookie{Name: "sysfield_team_session", Value: "team"})
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 || len(w.Result().Cookies()) != 3 {
		t.Fatalf("ambiguous identity not cleared: %d %v", w.Code, w.Result().Cookies())
	}
	for _, c := range w.Result().Cookies() {
		if c.MaxAge >= 0 {
			t.Fatal("cookie not expired")
		}
	}
}

func TestLegacyCookiesRequireNewLoginAndAreExpired(t *testing.T) {
	s := New(Dependencies{})
	r := httptest.NewRequest("GET", "/auth/session", nil)
	for _, name := range []string{"cyberfield_session", "cyberfield_team_session", "cyberfield_oauth_flow"} {
		r.AddCookie(&http.Cookie{Name: name, Value: "old-private-token"})
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"user":null`) {
		t.Fatalf("legacy identity accepted: %s", w.Body.String())
	}
	expired := map[string]bool{}
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			expired[c.Name] = true
		}
	}
	for _, name := range []string{"cyberfield_session", "cyberfield_team_session", "cyberfield_oauth_flow"} {
		if !expired[name] {
			t.Fatalf("legacy cookie not expired: %s", name)
		}
	}
}

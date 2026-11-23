package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

const submitPattern = "POST /v1/contestant/assignments/{assignment_id}/submissions"

// serveAudited sends one request through the audit wrapper in front of a mux that answers 200.
func serveAudited(t *testing.T, p *identity.Principal, write func(http.ResponseWriter)) http.Header {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc(submitPattern, func(w http.ResponseWriter, r *http.Request) { write(w) })
	r := httptest.NewRequest("POST", "/v1/contestant/assignments/assign-secret-1/submissions?token=query-secret", strings.NewReader(`{"flag":"body-secret"}`))
	if p != nil {
		r = r.WithContext(authentication.WithPrincipal(r.Context(), *p))
	}
	w := httptest.NewRecorder()
	auditHeaders(mux).ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("status %d", w.Code)
	}
	return w.Header()
}

func answer200(w http.ResponseWriter) { w.WriteHeader(200) }

func TestAuditNamesTheTeamAndTheRouteTemplateOfAnAuthenticatedCall(t *testing.T) {
	h := serveAudited(t, &identity.Principal{Kind: identity.Team, SubjectID: "red", CampaignID: "c", TeamID: "red"}, answer200)
	want := map[string]string{
		"X-Sysfield-Audit-Kind": "team", "X-Sysfield-Audit-Campaign": "c", "X-Sysfield-Audit-Team": "red",
		"X-Sysfield-Audit-Subject": "red", "X-Sysfield-Audit-Route": submitPattern,
	}
	for name, value := range want {
		if got := h.Get(name); got != value {
			t.Errorf("%s = %q, want %q", name, got, value)
		}
	}
}

func TestAuditNamesAnAdministratorAndAServiceWithoutATeam(t *testing.T) {
	admin := serveAudited(t, &identity.Principal{Kind: identity.User, SubjectID: "11111111-2222", Role: "admin"}, answer200)
	if admin.Get("X-Sysfield-Audit-Kind") != "admin" || admin.Get("X-Sysfield-Audit-Subject") != "11111111-2222" || admin.Get("X-Sysfield-Audit-Team") != "" {
		t.Fatalf("administrator headers: %v", admin)
	}
	service := serveAudited(t, &identity.Principal{Kind: identity.Service, SubjectID: "scorer", Bounds: identity.Bounds{CampaignID: "c"}}, answer200)
	if service.Get("X-Sysfield-Audit-Kind") != "service" || service.Get("X-Sysfield-Audit-Subject") != "scorer" || service.Get("X-Sysfield-Audit-Campaign") != "c" {
		t.Fatalf("service headers: %v", service)
	}
}

func TestAuditOfATeamScopedBrowserSessionIsATeamCall(t *testing.T) {
	h := serveAudited(t, &identity.Principal{Kind: identity.User, SubjectID: "u-1", ScopeCampaignID: "c", ScopeTeamID: "blue", Role: "contestant"}, answer200)
	if h.Get("X-Sysfield-Audit-Kind") != "team" || h.Get("X-Sysfield-Audit-Team") != "blue" || h.Get("X-Sysfield-Audit-Campaign") != "c" {
		t.Fatalf("scoped session headers: %v", h)
	}
}

func TestAnUnauthenticatedCallCarriesOnlyTheRoute(t *testing.T) {
	h := serveAudited(t, nil, answer200)
	if h.Get("X-Sysfield-Audit-Route") != submitPattern {
		t.Fatalf("route %q", h.Get("X-Sysfield-Audit-Route"))
	}
	for _, name := range []string{"Kind", "Campaign", "Team", "Subject"} {
		if v := h.Get("X-Sysfield-Audit-" + name); v != "" {
			t.Errorf("an unauthenticated call must not name a caller: %s=%q", name, v)
		}
	}
}

func TestAuditNeverCarriesPathValuesQueryOrBody(t *testing.T) {
	h := serveAudited(t, &identity.Principal{Kind: identity.Team, SubjectID: "red", CampaignID: "c", TeamID: "red"}, answer200)
	for name, values := range h {
		for _, v := range values {
			for _, secret := range []string{"assign-secret-1", "query-secret", "body-secret"} {
				if strings.Contains(v, secret) {
					t.Errorf("%s leaks %q: %q", name, secret, v)
				}
			}
		}
	}
}

func TestAuditHeadersAreAddedEvenWhenTheHandlerOnlyWritesABody(t *testing.T) {
	h := serveAudited(t, &identity.Principal{Kind: identity.Team, SubjectID: "red", CampaignID: "c", TeamID: "red"},
		func(w http.ResponseWriter) { _, _ = w.Write([]byte("{}")) })
	if h.Get("X-Sysfield-Audit-Team") != "red" {
		t.Fatalf("no audit headers on an implicit 200: %v", h)
	}
}

func TestAHandlerThatNamesTheCallerItselfIsNotOverwritten(t *testing.T) {
	// The team login runs before any principal exists and states the verified identity itself.
	h := serveAudited(t, nil, func(w http.ResponseWriter) {
		setAuditIdentity(w.Header(), "team", "login-campaign", "login-team", "")
		w.WriteHeader(200)
	})
	if h.Get("X-Sysfield-Audit-Team") != "login-team" || h.Get("X-Sysfield-Audit-Kind") != "team" || h.Get("X-Sysfield-Audit-Route") != submitPattern {
		t.Fatalf("login headers: %v", h)
	}
}

func TestAuditValuesCannotInjectHeaderLines(t *testing.T) {
	h := serveAudited(t, &identity.Principal{Kind: identity.Service, SubjectID: "svc\r\nX-Injected: 1", Bounds: identity.Bounds{CampaignID: "c"}}, answer200)
	if h.Get("X-Injected") != "" || strings.ContainsAny(h.Get("X-Sysfield-Audit-Subject"), "\r\n") {
		t.Fatalf("header injection: %q", h.Get("X-Sysfield-Audit-Subject"))
	}
}

func TestAuditWrapperKeepsFlushingForStreamingHandlers(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/stream", func(w http.ResponseWriter, r *http.Request) {
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flush through the wrapper: %v", err)
		}
		if _, ok := w.(http.Flusher); !ok {
			t.Error("wrapper hides http.Flusher")
		}
	})
	w := httptest.NewRecorder()
	auditHeaders(mux).ServeHTTP(w, httptest.NewRequest("GET", "/v1/stream", nil))
	if !w.Flushed {
		t.Fatal("the response was not flushed")
	}
}

type internalTokenStub struct{ principal identity.Principal }

func (s internalTokenStub) Authenticate(context.Context, string) (identity.Principal, error) {
	return s.principal, nil
}

// realServer is the production composition (New mounts /v1/ behind authentication), with the caller
// supplied through the internal-token path so no database is needed.
func realServer(p identity.Principal) *Server {
	return New(Dependencies{InternalTokens: internalTokenStub{principal: p}})
}

func call(s *Server, method, target, bearer string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, target, nil)
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestTheRealServerAuditsARejectedCallWithItsCallerAndRouteTemplate(t *testing.T) {
	s := realServer(identity.Principal{Kind: identity.Team, SubjectID: "red", CampaignID: "c", TeamID: "red"})
	// An administrator-only route called by a team: refused, and still attributed.
	w := call(s, "POST", "/v1/verify-flag?token=query-secret", "cf_internal_x")
	if w.Code != 403 {
		t.Fatalf("status %d", w.Code)
	}
	for name, want := range map[string]string{
		"X-Sysfield-Audit-Kind": "team", "X-Sysfield-Audit-Campaign": "c", "X-Sysfield-Audit-Team": "red",
		"X-Sysfield-Audit-Route": "POST /v1/verify-flag",
	} {
		if got := w.Header().Get(name); got != want {
			t.Errorf("%s = %q, want %q (the headers must come from the authenticated inner mux, not the outer one)", name, got, want)
		}
	}
	for _, values := range w.Header() {
		for _, v := range values {
			if strings.Contains(v, "query-secret") {
				t.Fatalf("a header carries the query string: %q", v)
			}
		}
	}
}

func TestTheRealServerNamesNoCallerForAnUnauthenticatedV1Call(t *testing.T) {
	w := call(realServer(identity.Principal{}), "GET", "/v1/contestant/campaigns", "")
	if w.Code != 401 {
		t.Fatalf("status %d", w.Code)
	}
	if w.Header().Get("X-Sysfield-Audit-Route") != "/v1/" {
		t.Errorf("route %q: a call rejected before routing is known only by the coarse /v1/ pattern", w.Header().Get("X-Sysfield-Audit-Route"))
	}
	for _, name := range []string{"Kind", "Campaign", "Team", "Subject"} {
		if v := w.Header().Get("X-Sysfield-Audit-" + name); v != "" {
			t.Errorf("an unauthenticated call must not name a caller: %s=%q", name, v)
		}
	}
}

func TestTheRealServerStampsAPublicRoute(t *testing.T) {
	w := call(realServer(identity.Principal{}), "GET", "/health", "")
	if w.Code != 200 || w.Header().Get("X-Sysfield-Audit-Route") != "GET /health" {
		t.Fatalf("status %d route %q", w.Code, w.Header().Get("X-Sysfield-Audit-Route"))
	}
}

func TestAuditKindOfEveryKindOfCaller(t *testing.T) {
	for name, tc := range map[string]struct {
		p    identity.Principal
		team string
		want string
	}{
		"administrator":       {identity.Principal{Kind: identity.User, Role: "admin"}, "", "admin"},
		"super administrator": {identity.Principal{Kind: identity.User, Role: "super_admin"}, "", "admin"},
		"service":             {identity.Principal{Kind: identity.Service}, "", "service"},
		"team token":          {identity.Principal{Kind: identity.Team, TeamID: "red"}, "red", "team"},
		"scoped session":      {identity.Principal{Kind: identity.User, Role: "admin", ScopeCampaignID: "c", ScopeTeamID: "t"}, "t", "team"},
		"plain user":          {identity.Principal{Kind: identity.User, Role: "contestant"}, "", "user"},
	} {
		if got := auditKind(tc.p, tc.team); got != tc.want {
			t.Errorf("%s: kind %q, want %q", name, got, tc.want)
		}
	}
}

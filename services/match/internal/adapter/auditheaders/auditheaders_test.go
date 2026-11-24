package auditheaders

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

func serve(t *testing.T, p identity.Principal, handler http.HandlerFunc) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/things/{id}", handler)
	rec := httptest.NewRecorder()
	Wrap(mux, func(*http.Request) identity.Principal { return p }).ServeHTTP(rec, httptest.NewRequest("GET", "/v1/things/secret-id?token=abc", nil))
	return rec
}

func TestTheWrapperStatesTheCallerAndTheMatchedTemplateAtTheFirstWrite(t *testing.T) {
	rec := serve(t, identity.Principal{Kind: identity.Team, SubjectID: "u1", CampaignID: "c1", TeamID: "t1"}, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	require.Equal(t, "team", rec.Header().Get(KindHeader))
	require.Equal(t, "c1", rec.Header().Get(CampaignHeader))
	require.Equal(t, "t1", rec.Header().Get(TeamHeader))
	require.Equal(t, "u1", rec.Header().Get(SubjectHeader))
	require.Equal(t, "GET /v1/things/{id}", rec.Header().Get(RouteHeader))
	for _, name := range []string{KindHeader, CampaignHeader, TeamHeader, SubjectHeader, RouteHeader} {
		require.NotContains(t, rec.Header().Get(name), "secret-id")
		require.NotContains(t, rec.Header().Get(name), "abc")
	}
}

func TestTheCallerIsReadWhenTheFirstByteIsWrittenSoAHandlerMayAuthenticateItself(t *testing.T) {
	var current identity.Principal
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/things/{id}", func(w http.ResponseWriter, r *http.Request) {
		current = identity.Principal{Kind: identity.User, SubjectID: "late"} // known only after the handler authenticated
		w.WriteHeader(http.StatusAccepted)
	})
	rec := httptest.NewRecorder()
	Wrap(mux, func(*http.Request) identity.Principal { return current }).ServeHTTP(rec, httptest.NewRequest("GET", "/v1/things/x", nil))
	require.Equal(t, "late", rec.Header().Get(SubjectHeader))
}

func TestNoCallerMeansOnlyTheRouteAndAHandlerSetValueIsKept(t *testing.T) {
	rec := serve(t, identity.Principal{}, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(401) })
	require.Empty(t, rec.Header().Get(KindHeader))
	require.Equal(t, "GET /v1/things/{id}", rec.Header().Get(RouteHeader))
	rec = serve(t, identity.Principal{Kind: identity.User, SubjectID: "wrapper"}, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set(SubjectHeader, "handler")
		w.WriteHeader(200)
	})
	require.Equal(t, "handler", rec.Header().Get(SubjectHeader), "what a handler or a proxied upstream already stated wins")
}

func TestKindIsServiceThenAdminThenTeamElseUser(t *testing.T) {
	require.Equal(t, "service", KindOf(identity.Principal{Kind: identity.Service}, "t"))
	require.Equal(t, "team", KindOf(identity.Principal{Kind: identity.User}, "t"))
	require.Equal(t, "user", KindOf(identity.Principal{Kind: identity.User}, ""))
}

func TestAValueStaysOnOneBoundedHeaderLine(t *testing.T) {
	require.Equal(t, "a?b?c", Safe("a\nb\rc"))
	require.Len(t, Safe(strings.Repeat("x", 1000)), ValueLimit)
}

package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/auditheaders"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func auditReader() fakeReader {
	return fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{
		ID: "asg-1", CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team", ScenarioRevisionID: "rev-9"}}}
}

func auditHeadersOf(rec *httptest.ResponseRecorder) map[string]string {
	out := map[string]string{}
	for _, name := range []string{auditheaders.KindHeader, auditheaders.CampaignHeader, auditheaders.TeamHeader, auditheaders.SubjectHeader, auditheaders.RouteHeader} {
		out[name] = rec.Header().Get(name)
	}
	return out
}

// Observation reads are served here, not by the API, so the proxy in front can only attribute them if the gateway
// states the caller too (a production audit run found a third of all /v1 lines with no caller and no route).
func TestAnAuthenticatedObservationReadStatesItsCallerAndTheRouteTemplateForTheAuditLine(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"observations":[]}`))
	}))
	defer upstream.Close()
	h := newTestHandler(t, auditReader(), upstream.URL, "http://loki.invalid")
	for _, route := range []string{"observations", "observations/export"} {
		rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/"+route, "campaign-1/team-a")
		got := auditHeadersOf(rec)
		require.Equal(t, "team", got[auditheaders.KindHeader], route)
		require.Equal(t, "campaign-1", got[auditheaders.CampaignHeader], route)
		require.Equal(t, "team-a", got[auditheaders.TeamHeader], route)
		require.Equal(t, "user-team-a", got[auditheaders.SubjectHeader], route)
		require.Equal(t, "GET /v1/assignments/{assignment_id}/"+route, got[auditheaders.RouteHeader], route+": the template, never the assignment id")
	}
}

func TestTheStreamStatesItsCallerBeforeTheFirstByteLikeEveryOtherRoute(t *testing.T) {
	h := newTestHandler(t, auditReader(), "http://upstream.invalid", "http://loki.invalid")
	rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations/stream?event_type=x%22%7D%20or%20%7Btopology%3D%22other", "campaign-1/team-a")
	require.Equal(t, http.StatusBadRequest, rec.Code, "refused after authentication")
	got := auditHeadersOf(rec)
	require.Equal(t, "team-a", got[auditheaders.TeamHeader], "a refused request still says who asked")
	require.Equal(t, "GET /v1/assignments/{assignment_id}/observations/stream", got[auditheaders.RouteHeader])
}

func TestARequestThatFailsAuthenticationStatesTheRouteAndNoCaller(t *testing.T) {
	h := newTestHandler(t, auditReader(), "http://upstream.invalid", "")
	rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations/export", "not-a-token")
	require.Equal(t, http.StatusUnauthorized, rec.Code)
	got := auditHeadersOf(rec)
	require.Equal(t, "GET /v1/assignments/{assignment_id}/observations/export", got[auditheaders.RouteHeader])
	for _, name := range []string{auditheaders.KindHeader, auditheaders.CampaignHeader, auditheaders.TeamHeader, auditheaders.SubjectHeader} {
		require.Empty(t, got[name], name+": an unauthenticated caller is not named")
	}
}

func TestTheAuditHeadersNeverCarryAPathValueAQueryOrATokenAndSayWhoAnotherTeamsReaderWas(t *testing.T) {
	h := newTestHandler(t, auditReader(), "http://upstream.invalid", "")
	rec := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations/export?cursor=secret-cursor", "campaign-1/team-b")
	require.Equal(t, http.StatusForbidden, rec.Code, "another team's read is refused")
	all := strings.Join([]string{rec.Header().Get(auditheaders.KindHeader), rec.Header().Get(auditheaders.CampaignHeader), rec.Header().Get(auditheaders.TeamHeader),
		rec.Header().Get(auditheaders.SubjectHeader), rec.Header().Get(auditheaders.RouteHeader)}, "|")
	require.NotContains(t, all, "asg-1")
	require.NotContains(t, all, "secret-cursor")
	require.NotContains(t, all, "campaign-1/team-b", "the session token is never an audit value")
	require.Equal(t, "team-b", rec.Header().Get(auditheaders.TeamHeader), "the audit names the team that tried, not the owner")
}

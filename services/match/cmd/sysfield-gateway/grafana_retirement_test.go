package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/matches"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type retirementReader struct {
	fakeReader
	retired           bool
	membershipRetired bool
}

func (r *retirementReader) GetAssignment(_ context.Context, id string) (assignmentquery.Assignment, error) {
	return assignmentquery.Assignment{Release: release.Evaluate(release.Auto, true, nil), Assignment: campaign.Assignment{ID: id, CampaignID: "campaign-1", RedTeamID: "red", BlueTeamID: "team-a", ScenarioRevisionID: "rev", Retired: id == "old" && r.retired}}, nil
}
func (r *retirementReader) ListMatches(context.Context, string) ([]matches.Match, error) {
	return []matches.Match{{ID: "match-1", CampaignID: "campaign-1", RedTeamID: "red", BlueTeamID: "team-a", Environments: []matches.Environment{{AssignmentID: "current"}, {AssignmentID: "old", Retired: r.membershipRetired}}}}, nil
}

type retirementProvisioner struct{ calls int }

func (p *retirementProvisioner) Ensure(context.Context, string, string, string) (int64, error) {
	p.calls++
	return 7, nil
}

func TestGrafanaBlueDeniedEvenWithExistingCookieAndQueries(t *testing.T) {
	upstreamCalls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { upstreamCalls++; w.WriteHeader(204) }))
	defer upstream.Close()
	target, err := url.Parse(upstream.URL)
	require.NoError(t, err)
	reader := &retirementReader{}
	provisioner := &retirementProvisioner{}
	h := &handler{auth: authentication.Authenticator{Sessions: fakeSessions{}, Origin: "https://example.test", Key: []byte("test-csrf")}, reader: reader, matches: reader, grafanaAdmin: provisioner, grafanaProxy: httputil.NewSingleHostReverseProxy(target)}
	request := func(method, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, nil)
		sum := sha256.Sum256([]byte("campaign-1/team-a"))
		r.Header.Set("Origin", h.auth.Origin)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", authentication.CSRF(h.auth.Key, hex.EncodeToString(sum[:])))
		r.AddCookie(&http.Cookie{Name: "sysfield_session", Value: "campaign-1/team-a"})
		r.AddCookie(&http.Cookie{Name: grafanaMatchCookie, Value: "campaign-1.match-1"})
		w := httptest.NewRecorder()
		h.handleGrafana(w, r)
		return w
	}
	require.Equal(t, 403, request("GET", "/grafana/explore?campaign_id=campaign-1&match_id=match-1").Code)
	reader.retired = true // Match listing may still be a pre-retirement snapshot.
	for _, path := range []string{"/grafana/explore", "/grafana/api/datasources/proxy/uid/sysfield-loki/loki/api/v1/query_range?query=%7Btopology%3D~%22.%2B%22%7D"} {
		require.Equal(t, 403, request("GET", path).Code)
	}
	require.Equal(t, 403, request("POST", "/grafana/api/ds/query").Code)
	require.Zero(t, upstreamCalls)
	require.Zero(t, provisioner.calls)
}

func TestGrafanaRetiredHistoryDeniesBlueButKeepsAdminAndExactCurrentReads(t *testing.T) {
	for _, membershipOnly := range []bool{false, true} {
		reader := &retirementReader{retired: !membershipOnly, membershipRetired: membershipOnly}
		h := &handler{auth: authentication.Authenticator{Sessions: fakeSessions{}}, reader: reader, matches: reader}
		for _, admin := range []bool{false, true} {
			p := identity.Principal{Kind: identity.User, SubjectID: "user", CampaignID: "campaign-1", TeamID: "team-a"}
			if admin {
				p.Role = "admin"
			}
			r := httptest.NewRequest("GET", "/grafana/?match_id=match-1", nil)
			w := httptest.NewRecorder()
			_, ok := h.grafanaOrganization(w, r, p)
			require.Equal(t, admin, ok)
			if !admin {
				require.Equal(t, 403, w.Code)
			}
		}
		r := httptest.NewRequest("GET", "/", nil)
		r.SetPathValue("assignment_id", "current")
		r.AddCookie(&http.Cookie{Name: "sysfield_session", Value: "campaign-1/team-a"})
		for _, action := range []string{authorization.ObservationsRead, authorization.ObservationsExport} {
			w := httptest.NewRecorder()
			_, _, ok := h.authorizeAction(w, r, action)
			require.True(t, ok, w.Body.String())
		}
	}
}

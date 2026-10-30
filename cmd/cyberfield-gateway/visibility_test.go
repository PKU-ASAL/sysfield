package main

import (
	"context"
	"errors"
	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"github.com/pku-asal/cyberfield/internal/app/assignmentquery"
	"github.com/pku-asal/cyberfield/internal/app/authorization"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"net/http"
	"net/http/httptest"
	"testing"
)

type restrictedReader struct{ fakeReader }

func (restrictedReader) GetVisibility(context.Context, string) (scenario.Visibility, error) {
	return scenario.ParseVisibility(map[string]string{"contestant_view": "full", "contestant_observation": "admin-only"})
}
func TestRestrictedObservationsNeverReachUpstream(t *testing.T) {
	reader := restrictedReader{fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "asg-1", CampaignID: "campaign-1", RedTeamID: "red-team", BlueTeamID: "team-a"}}}}
	h := newTestHandler(t, reader, "http://unused.invalid", "http://unused.invalid")
	for _, suffix := range []string{"", "/stream", "/export"} {
		r := doRequest(h, "GET", "/v1/assignments/asg-1/observations"+suffix, "campaign-1/team-a")
		if r.Code != 403 {
			t.Errorf("%s: status=%d", suffix, r.Code)
		}
	}
}

func (f fakeReader) GetVisibility(context.Context, string) (scenario.Visibility, error) {
	return scenario.ParseVisibility(map[string]string{"contestant_view": "full", "contestant_observation": "assignment"})
}
func (r *exportMutableAssignment) GetVisibility(context.Context, string) (scenario.Visibility, error) {
	return scenario.ParseVisibility(map[string]string{"contestant_view": "full", "contestant_observation": "assignment"})
}

type policyReader struct {
	fakeReader
	metadata map[string]string
	failure  error
}

func TestDeletedScenarioVisibilityRemainsAdministratorOnly(t *testing.T) {
	for _, admin := range []bool{false, true} {
		r := &policyReader{failure: scenario.ErrNotFound}
		h := &handler{reader: r}
		w := httptest.NewRecorder()
		ok := h.authorizeVisibility(w, httptest.NewRequest("GET", "/", nil), "deleted", admin)
		if ok != admin {
			t.Errorf("admin=%v authorized=%v status=%d", admin, ok, w.Code)
		}
	}
}

func (r *policyReader) GetVisibility(context.Context, string) (scenario.Visibility, error) {
	if r.failure != nil {
		return scenario.Visibility{}, r.failure
	}
	return scenario.ParseVisibility(r.metadata)
}
func TestVisibilityRecheckedOnEachRequest(t *testing.T) {
	r := &policyReader{fakeReader: fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "asg-1", CampaignID: "campaign-1", RedTeamID: "red", BlueTeamID: "team-a"}}}, metadata: map[string]string{"contestant_view": "full", "contestant_observation": "assignment"}}
	h := &handler{auth: authentication.Authenticator{Sessions: fakeSessions{}}, reader: r, matches: r}
	request := httptest.NewRequest("GET", "/", nil)
	request.SetPathValue("assignment_id", "asg-1")
	request.AddCookie(&http.Cookie{Name: "cyberfield_session", Value: "campaign-1/team-a"})
	for _, tc := range []struct {
		obs     string
		failure error
		want    int
	}{{"assignment", nil, 200}, {"admin-only", nil, 403}, {"invalid", nil, 503}, {"assignment", errors.New("offline"), 503}} {
		r.metadata["contestant_observation"] = tc.obs
		r.failure = tc.failure
		w := httptest.NewRecorder()
		h.authorizeAction(w, request, authorization.ObservationsRead)
		if w.Code != tc.want {
			t.Errorf("%s status=%d want=%d", tc.obs, w.Code, tc.want)
		}
	}
}

func TestGrafanaVisibilityForSelectedMatch(t *testing.T) {
	for _, obs := range []string{"assignment", "admin-only", "invalid"} {
		for _, admin := range []bool{false, true} {
			r := &policyReader{fakeReader: fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "asg-1", CampaignID: "campaign-1", RedTeamID: "red", BlueTeamID: "team-a"}}}, metadata: map[string]string{"contestant_view": "full", "contestant_observation": obs}}
			groups, _ := r.ListMatches(context.Background(), "campaign-1")
			h := &handler{reader: r, matches: r}
			request := httptest.NewRequest("GET", "/grafana/?match_id="+groups[0].ID, nil)
			p := identity.Principal{Kind: identity.User, SubjectID: "u", CampaignID: "campaign-1", TeamID: "team-a"}
			if admin {
				p.Role = "admin"
			}
			w := httptest.NewRecorder()
			_, ok := h.grafanaOrganization(w, request, p)
			want := admin && (obs == "assignment" || obs == "admin-only")
			if ok != want {
				t.Errorf("obs=%s admin=%v status=%d", obs, admin, w.Code)
			}
		}
	}
}

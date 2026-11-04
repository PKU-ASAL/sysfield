package httpapi

import (
	"context"
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/matches"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestObservationReferencesRequireCurrentMatchBlue(t *testing.T) {
	s := &Server{
		scenarios:   fullVisibilityCatalog(),
		assignments: assignmentStub{row: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "red", RedTeamID: "red", BlueTeamID: "blue"}}},
		matches:     matchReaderStub{groups: []matches.Match{{ID: "g", RedTeamID: "red", BlueTeamID: "blue", Environments: []matches.Environment{{AssignmentID: "a"}}}}},
	}
	for _, team := range []string{"red", "blue", "other"} {
		r := httptest.NewRequest("GET", "/v1/assignments/a/observations", nil)
		r.SetPathValue("assignment_id", "a")
		r = r.WithContext(authentication.WithPrincipal(r.Context(), identity.Principal{Kind: identity.Team, SubjectID: team, CampaignID: "c", TeamID: team}))
		w := httptest.NewRecorder()
		s.requireAssignment(authorization.ObservationsRead, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })(w, r)
		if team == "blue" {
			require.Equal(t, 204, w.Code)
		} else {
			require.Equal(t, 403, w.Code)
		}
	}
}

func TestOffensiveMatchObserverCanReadAllChildObservations(t *testing.T) {
	s := &Server{
		scenarios:   fullVisibilityCatalog(),
		assignments: assignmentStub{row: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "red", RedTeamID: "red"}}},
		matches:     matchReaderStub{groups: []matches.Match{{ID: "g", CampaignID: "c", RedTeamID: "red", BlueTeamID: "blue", Environments: []matches.Environment{{AssignmentID: "a"}}}}},
	}
	for _, team := range []string{"blue", "red"} {
		r := httptest.NewRequest("GET", "/v1/assignments/a/observations", nil)
		r.SetPathValue("assignment_id", "a")
		r = r.WithContext(authentication.WithPrincipal(r.Context(), identity.Principal{Kind: identity.Team, SubjectID: team, CampaignID: "c", TeamID: team}))
		w := httptest.NewRecorder()
		s.requireAssignment(authorization.ObservationsRead, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })(w, r)
		if team == "blue" {
			require.Equal(t, 204, w.Code)
		} else {
			require.Equal(t, 403, w.Code)
		}
	}
}

func TestObservationRejectsLegacySeatWithoutAggregateMembership(t *testing.T) {
	s := &Server{
		scenarios:   fullVisibilityCatalog(),
		assignments: assignmentStub{row: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "a", CampaignID: "c", RedTeamID: "red", BlueTeamID: "blue"}}},
		matches:     matchReaderStub{},
	}
	r := httptest.NewRequest("GET", "/v1/assignments/a/observations", nil)
	r.SetPathValue("assignment_id", "a")
	r = r.WithContext(authentication.WithPrincipal(r.Context(), identity.Principal{Kind: identity.Team, SubjectID: "blue", CampaignID: "c", TeamID: "blue"}))
	w := httptest.NewRecorder()
	s.requireAssignment(authorization.ObservationsRead, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })(w, r)
	require.Equal(t, 403, w.Code)
}

func TestRetiredAssignmentsRejectAllCompetitorReads(t *testing.T) {
	for _, action := range []string{authorization.EnvironmentRead, authorization.ObservationsRead, authorization.ObservationsExport} {
		for _, team := range []string{"red", "blue"} {
			t.Run(action+"/"+team, func(t *testing.T) {
				s := &Server{
					assignments: assignmentStub{row: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "a", CampaignID: "c", RedTeamID: "red", BlueTeamID: "blue", Retired: true, HistoryVisible: true}}},
					matches:     matchReaderStub{groups: []matches.Match{{ID: "m", RedTeamID: "red", BlueTeamID: "blue", Environments: []matches.Environment{{AssignmentID: "a", Retired: true}}}}},
				}
				r := httptest.NewRequest("GET", "/v1/assignments/a", nil)
				r.SetPathValue("assignment_id", "a")
				r = r.WithContext(authentication.WithPrincipal(r.Context(), identity.Principal{Kind: identity.User, SubjectID: team, CampaignID: "c", TeamID: team}))
				w := httptest.NewRecorder()
				s.requireAssignment(action, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })(w, r)
				require.Equal(t, 403, w.Code)
			})
		}
	}
}

type competitorNames struct{}

func (competitorNames) TeamName(context.Context, string, string) (string, error) {
	return "Red", nil
}

func TestContestantInventoryExcludesRetiredEnvironments(t *testing.T) {
	s := &Server{participants: competitorNames{}, assignments: joinAssignmentStub{rows: []assignmentquery.Assignment{
		{Assignment: campaign.Assignment{ID: "current", CampaignID: "c", TeamID: "red", RedTeamID: "red"}},
		{Assignment: campaign.Assignment{ID: "old", Retired: true, HistoryVisible: true}},
	}}}
	r := httptest.NewRequest("GET", "/v1/contestant/me", nil)
	r = r.WithContext(authentication.WithPrincipal(r.Context(), identity.Principal{Kind: identity.User, SubjectID: "user", CampaignID: "c", TeamID: "red"}))
	w := httptest.NewRecorder()
	s.handleContestantMe(w, r)
	require.Equal(t, 200, w.Code)
	var body contestantMe
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Assignments, 1)
	require.Equal(t, "current", body.Assignments[0].AssignmentID)
}

func TestAdministratorsRetainRetiredEnvironmentReads(t *testing.T) {
	s := &Server{scenarios: fullVisibilityCatalog(), assignments: assignmentStub{row: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "a", CampaignID: "c", Retired: true}}}}
	for _, action := range []string{authorization.EnvironmentRead, authorization.ObservationsRead, authorization.ObservationsExport} {
		r := httptest.NewRequest("GET", "/v1/assignments/a", nil)
		r.SetPathValue("assignment_id", "a")
		r = r.WithContext(authentication.WithPrincipal(r.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}))
		w := httptest.NewRecorder()
		s.requireAssignment(action, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })(w, r)
		require.Equal(t, 204, w.Code, action)
	}
}

func TestRetiredProgressAndScenarioReadsAreDenied(t *testing.T) {
	s := &Server{
		assignments: assignmentStub{row: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "a", CampaignID: "c", RedTeamID: "red", Retired: true, HistoryVisible: true}}},
		campaigns:   scenarioOrdinalReader{},
	}
	for _, guard := range []func(http.HandlerFunc) http.HandlerFunc{s.requireFlagSubmitter, s.requireScenario} {
		r := httptest.NewRequest("GET", "/", nil)
		r.SetPathValue("assignment_id", "a")
		r.SetPathValue("revision_id", "old")
		r = r.WithContext(authentication.WithPrincipal(r.Context(), identity.Principal{Kind: identity.User, SubjectID: "user", CampaignID: "c", TeamID: "red"}))
		w := httptest.NewRecorder()
		guard(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })(w, r)
		require.Equal(t, 403, w.Code)
	}
}

package httpapi

import (
	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"github.com/pku-asal/cyberfield/internal/app/assignmentquery"
	"github.com/pku-asal/cyberfield/internal/app/authorization"
	"github.com/pku-asal/cyberfield/internal/app/matches"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/identity"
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

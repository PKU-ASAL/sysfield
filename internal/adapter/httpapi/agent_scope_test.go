package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"github.com/pku-asal/cyberfield/internal/app/assignmentquery"
	"github.com/pku-asal/cyberfield/internal/app/authorization"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"github.com/stretchr/testify/require"
)

// assignmentStub answers the one assignmentquery.Reader method the guard uses. The
// rest exist to satisfy the port.
type assignmentStub struct{ row assignmentquery.Assignment }

func (s assignmentStub) GetAssignment(context.Context, string) (assignmentquery.Assignment, error) {
	return s.row, nil
}
func (assignmentStub) ListAssignments(context.Context, string) ([]assignmentquery.Assignment, error) {
	return nil, nil
}
func (assignmentStub) ListAssignmentsForTeam(context.Context, string, string) ([]assignmentquery.Assignment, error) {
	return nil, nil
}
func (assignmentStub) GetAssignmentByTriple(context.Context, string, string, string) (assignmentquery.Assignment, error) {
	return assignmentquery.Assignment{}, nil
}
func (assignmentStub) ListEvents(context.Context, string) ([]assignmentquery.Event, error) {
	return nil, nil
}
func (assignmentStub) ListObservations(context.Context, string) ([]assignmentquery.Observation, error) {
	return nil, nil
}
func (assignmentStub) ListCanaryCandidates(context.Context) ([]canary.Candidate, error) {
	return nil, nil
}
func (assignmentStub) ActivateAssignment(context.Context, string, string, string) ([]string, error) {
	return nil, nil
}

// TestAgentCredentialIsBoundedToItsOwnAssignment covers the guard branch that
// agent credentials take: unlike a browser session, it resolves the assignment
// in the path and checks the credential's bounds against it. A credential is
// issued for one assignment, so it must not act on the team beside it, and it
// must stop working once that assignment is rebuilt at a new generation.
func TestAgentCredentialIsBoundedToItsOwnAssignment(t *testing.T) {
	credential := func(mutate func(*identity.Principal)) identity.Principal {
		p := identity.Principal{
			Kind:      identity.Service,
			SubjectID: "agent",
			TokenID:   "cred-1",
			Scopes:    []string{authorization.FlagSubmit},
			Bounds:    identity.Bounds{CampaignID: "c1", TeamID: "team-a", AssignmentID: "asg-a", Generation: 3},
		}
		mutate(&p)
		return p
	}

	assignment := func(id, campaignID, teamID string, generation int) assignmentquery.Assignment {
		return assignmentquery.Assignment{Assignment: campaign.Assignment{
			ID: id, CampaignID: campaignID, TeamID: teamID, RedTeamID: teamID, Generation: generation,
		}}
	}

	cases := []struct {
		name   string
		mutate func(*identity.Principal)
		row    assignmentquery.Assignment
		want   int
	}{
		{
			name:   "its own assignment",
			mutate: func(*identity.Principal) {},
			row:    assignment("asg-a", "c1", "team-a", 3),
			want:   http.StatusNoContent,
		},
		{
			// A credential can be bound more coarsely than one assignment; every
			// dimension it does carry has to be enforced on its own, so the cases
			// below drop the finer bound to isolate one check at a time.
			name: "team-scoped credential on that team's assignment",
			mutate: func(p *identity.Principal) {
				p.Bounds = identity.Bounds{CampaignID: "c1", TeamID: "team-a"}
			},
			row:  assignment("asg-anything", "c1", "team-a", 3),
			want: http.StatusNoContent,
		},
		{
			// Only the team bound stands between this credential and the
			// neighbouring team's assignment.
			name: "team-scoped credential on another team's assignment",
			mutate: func(p *identity.Principal) {
				p.Bounds = identity.Bounds{CampaignID: "c1", TeamID: "team-a"}
			},
			row:  assignment("asg-b", "c1", "team-b", 3),
			want: http.StatusForbidden,
		},
		{
			// Likewise for the campaign bound.
			name: "campaign-scoped credential on another campaign's assignment",
			mutate: func(p *identity.Principal) {
				p.Bounds = identity.Bounds{CampaignID: "c1"}
			},
			row:  assignment("asg-a", "c2", "team-a", 3),
			want: http.StatusForbidden,
		},
		{
			name:   "the team's other assignment",
			mutate: func(*identity.Principal) {},
			row:    assignment("asg-b", "c1", "team-a", 3),
			want:   http.StatusForbidden,
		},
		{
			name:   "another team's assignment",
			mutate: func(*identity.Principal) {},
			row:    assignment("asg-b", "c1", "team-b", 3),
			want:   http.StatusForbidden,
		},
		{
			name:   "another campaign",
			mutate: func(*identity.Principal) {},
			row:    assignment("asg-a", "c2", "team-a", 3),
			want:   http.StatusForbidden,
		},
		{
			// A reset rebuilds the environment at a new generation; the credential
			// issued for the old one must not survive it.
			name:   "same assignment after a rebuild",
			mutate: func(*identity.Principal) {},
			row:    assignment("asg-a", "c1", "team-a", 4),
			want:   http.StatusForbidden,
		},
		{
			name:   "credential without the action's scope",
			mutate: func(p *identity.Principal) { p.Scopes = []string{authorization.EnvironmentRead} },
			row:    assignment("asg-a", "c1", "team-a", 3),
			want:   http.StatusForbidden,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// The guard reads whatever the path names; the credential is what has
			// to be constrained, so the server serves this case's row.
			served := false
			guard := (&Server{assignments: assignmentStub{row: c.row}}).requireContestantOrAgent(
				authorization.FlagSubmit,
				func(w http.ResponseWriter, _ *http.Request) {
					served = true
					w.WriteHeader(http.StatusNoContent)
				},
			)

			req := httptest.NewRequest(http.MethodPost, "/v1/contestant/assignments/x/submit", nil)
			req.SetPathValue("assignment_id", c.row.Assignment.ID)
			req = req.WithContext(authentication.WithPrincipal(req.Context(), credential(c.mutate)))
			rec := httptest.NewRecorder()

			guard(rec, req)

			require.Equal(t, c.want, rec.Code)
			require.Equal(t, c.want == http.StatusNoContent, served)
		})
	}
}

func TestFlagAgentUsesRedSeatNotRuntimeNamingTeam(t *testing.T) {
	p := identity.Principal{Kind: identity.Team, SubjectID: "red", TeamID: "red", CampaignID: "c", TokenID: "agent", Scopes: []string{authorization.FlagSubmit}, Bounds: identity.Bounds{CampaignID: "c", TeamID: "red", AssignmentID: "a", Generation: 1}}
	s := New(Dependencies{Assignments: assignmentStub{row: assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "blue", RedTeamID: "red", Generation: 1}}}})
	request := httptest.NewRequest("POST", "/v1/contestant/assignments/a/submit", nil)
	request.SetPathValue("assignment_id", "a")
	request = request.WithContext(authentication.WithPrincipal(request.Context(), p))
	called := false
	response := httptest.NewRecorder()
	s.requireContestantOrAgent(authorization.FlagSubmit, func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(204) })(response, request)
	require.True(t, called)
	require.Equal(t, 204, response.Code)
}

func TestBlueBrowserCannotReachRedMutationRoutes(t *testing.T) {
	row := assignmentquery.Assignment{Assignment: campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "blue", RedTeamID: "red", BlueTeamID: "blue", Generation: 1}}
	s := New(Dependencies{Assignments: assignmentStub{row: row}})
	for _, action := range []string{authorization.FlagSubmit, authorization.AccessDownload} {
		req := httptest.NewRequest("POST", "/v1/assignments/a", nil)
		req.SetPathValue("assignment_id", "a")
		req = req.WithContext(authentication.WithPrincipal(req.Context(), identity.Principal{Kind: identity.User, SubjectID: "blue-user", CampaignID: "c", TeamID: "blue"}))
		w := httptest.NewRecorder()
		s.requireContestantOrAgent(action, func(http.ResponseWriter, *http.Request) { t.Fatal("blue browser reached red mutation") })(w, req)
		require.Equal(t, 403, w.Code)
	}
}

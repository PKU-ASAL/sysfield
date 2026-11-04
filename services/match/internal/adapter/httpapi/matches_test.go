package httpapi

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/matches"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
)

type matchReaderStub struct {
	groups []matches.Match
	err    error
}

type observerWriterStub struct {
	matchReaderStub
	groupID, blueID string
}

func (s *observerWriterStub) SetObserver(_ context.Context, _, groupID, blueID string) error {
	s.groupID, s.blueID = groupID, blueID
	return nil
}

func TestMatchObserverBindingIsAdminOnly(t *testing.T) {
	writer := &observerWriterStub{}
	s := &Server{matches: writer}
	for _, admin := range []bool{false, true} {
		p := identity.Principal{Kind: identity.User, SubjectID: "user"}
		if admin {
			p.Role = "admin"
		}
		r := httptest.NewRequest("POST", "/v1/campaigns/c/matches/g/observer", strings.NewReader(`{"blue_team_id":"blue"}`))
		r.SetPathValue("campaign_id", "c")
		r.SetPathValue("match_id", "g")
		r = r.WithContext(authentication.WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		s.requireAdmin(s.handleSetMatchObserver)(w, r)
		if admin {
			require.Equal(t, 204, w.Code)
			require.Equal(t, "g", writer.groupID)
			require.Equal(t, "blue", writer.blueID)
		} else {
			require.Equal(t, 403, w.Code)
			require.Empty(t, writer.groupID)
		}
	}
}

func (s matchReaderStub) ListMatches(context.Context, string) ([]matches.Match, error) {
	return s.groups, s.err
}

func TestMatchSummaryReadIsAdminOnly(t *testing.T) {
	s := &Server{matches: matchReaderStub{groups: []matches.Match{{
		ID: "group-1", CampaignID: "c", RedTeamID: "red", MaxActiveEnvironments: 1,
		Environments: []matches.Environment{{AssignmentID: "a", ScenarioRevisionID: "rev", Ordinal: 0}},
	}}}}
	r := httptest.NewRequest("GET", "/v1/campaigns/c/matches", nil)
	r.SetPathValue("campaign_id", "c")
	r = r.WithContext(authentication.WithPrincipal(r.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}))
	w := httptest.NewRecorder()
	s.requireAdmin(s.handleListMatches)(w, r)
	require.Equal(t, 200, w.Code)
	require.JSONEq(t, `{"matches":[{"id":"group-1","campaign_id":"c","red_team_id":"red","max_active_environments":1,"environments":[{"assignment_id":"a","scenario_revision_id":"rev","retired":false,"ordinal":0}]}]}`, w.Body.String())
}

package httpapi

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"github.com/pku-asal/cyberfield/internal/app/matchgroups"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"strings"
	"testing"
)

type matchGroupReaderStub struct {
	groups []matchgroups.Group
	err    error
}

type observerWriterStub struct {
	matchGroupReaderStub
	groupID, blueID string
}

func (s *observerWriterStub) SetObserver(_ context.Context, _, groupID, blueID string) error {
	s.groupID, s.blueID = groupID, blueID
	return nil
}

func TestMatchObserverBindingIsAdminOnly(t *testing.T) {
	writer := &observerWriterStub{}
	s := &Server{matchGroups: writer}
	for _, admin := range []bool{false, true} {
		p := identity.Principal{Kind: identity.User, SubjectID: "user"}
		if admin {
			p.Role = "admin"
		}
		r := httptest.NewRequest("POST", "/v1/campaigns/c/match-groups/g/observer", strings.NewReader(`{"blue_team_id":"blue"}`))
		r.SetPathValue("campaign_id", "c")
		r.SetPathValue("match_group_id", "g")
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

func (s matchGroupReaderStub) ListGroups(context.Context, string) ([]matchgroups.Group, error) {
	return s.groups, s.err
}

func TestMatchGroupReadIsAdminOnly(t *testing.T) {
	s := &Server{matchGroups: matchGroupReaderStub{groups: []matchgroups.Group{{
		ID: "group-1", CampaignID: "c", RedTeamID: "red", MaxActiveEnvironments: 1,
		Environments: []matchgroups.Environment{{AssignmentID: "a", ScenarioRevisionID: "rev", Ordinal: 0}},
	}}}}
	r := httptest.NewRequest("GET", "/v1/campaigns/c/match-groups", nil)
	r.SetPathValue("campaign_id", "c")
	r = r.WithContext(authentication.WithPrincipal(r.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}))
	w := httptest.NewRecorder()
	s.requireAdmin(s.handleListMatchGroups)(w, r)
	require.Equal(t, 200, w.Code)
	require.JSONEq(t, `{"match_groups":[{"id":"group-1","campaign_id":"c","red_team_id":"red","max_active_environments":1,"environments":[{"assignment_id":"a","scenario_revision_id":"rev","ordinal":0}]}]}`, w.Body.String())
}

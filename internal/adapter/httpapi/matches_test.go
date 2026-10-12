package httpapi

import (
	"context"
	"errors"
	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"github.com/pku-asal/cyberfield/internal/app/matchgroups"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
)

type matchReaderStub struct {
	err   error
	calls int
}

type matchGroupReaderStub struct {
	groups []matchgroups.Group
	err    error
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
	require.JSONEq(t, `{"match_groups":[{"id":"group-1","campaign_id":"c","red_team_id":"red","finalized":false,"max_active_environments":1,"environments":[{"assignment_id":"a","scenario_revision_id":"rev","ordinal":0}]}]}`, w.Body.String())
}

func (s *matchReaderStub) ListMatches(context.Context, string) ([]campaign.Match, error) {
	s.calls++
	return []campaign.Match{}, s.err
}
func TestMatchReadIsAdminOnlyAndFailureIsNotEmpty(t *testing.T) {
	for _, admin := range []bool{false, true} {
		reader := &matchReaderStub{}
		s := &Server{matches: reader}
		p := identity.Principal{Kind: identity.User, SubjectID: "user"}
		if admin {
			p.Role = "admin"
		}
		r := httptest.NewRequest("GET", "/v1/campaigns/c/matches", nil)
		r.SetPathValue("campaign_id", "c")
		r = r.WithContext(authentication.WithPrincipal(r.Context(), p))
		w := httptest.NewRecorder()
		s.requireAdmin(s.handleListMatches)(w, r)
		if !admin {
			require.Equal(t, 403, w.Code)
			require.Zero(t, reader.calls)
			continue
		}
		require.Equal(t, 200, w.Code)
		require.JSONEq(t, `{"matches":[]}`, w.Body.String())
		reader.err = errors.New("database offline")
		w = httptest.NewRecorder()
		s.requireAdmin(s.handleListMatches)(w, r)
		require.Equal(t, 503, w.Code)
	}
}

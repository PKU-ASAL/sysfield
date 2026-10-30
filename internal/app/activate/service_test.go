package activate_test

import (
	"context"
	"errors"
	"github.com/pku-asal/cyberfield/internal/app/coordination"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/activate"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type repository struct {
	assignment campaign.Assignment
	calls      int
	deadline   time.Time
	err        error
}

func (r *repository) GetAssignment(context.Context, string) (campaign.Assignment, error) {
	return r.assignment, nil
}
func (r *repository) ActivateAssignmentWithDeadline(_ context.Context, campaignID, teamID, id string, deadline time.Time) ([]string, error) {
	r.calls++
	r.deadline = deadline
	return []string{"old"}, r.err
}

type revoker struct{ calls int }

func (r *revoker) RevokeAccess(context.Context, string) error {
	r.calls++
	return errors.New("dataplane unavailable")
}
func TestServiceAuthorizesPrincipalAndKeepsCommittedSwitchOnRevokeFailure(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		p    identity.Principal
		err  error
	}{
		{"anonymous", identity.Principal{}, identity.ErrUnauthenticated},
		{"other team", identity.Principal{SubjectID: "user", Kind: identity.User, CampaignID: "camp", TeamID: "other"}, identity.ErrForbidden},
		{"agent", identity.Principal{SubjectID: "user", Kind: identity.User, CampaignID: "camp", TeamID: "team", TokenID: "token"}, identity.ErrForbidden},
		{"service", identity.Principal{SubjectID: "svc", Kind: identity.Service, CampaignID: "camp", TeamID: "team"}, identity.ErrForbidden},
		{"contestant", identity.Principal{SubjectID: "user", Kind: identity.User, CampaignID: "camp", TeamID: "team"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &repository{assignment: campaign.Assignment{ID: "a", CampaignID: "camp", TeamID: "team", RedTeamID: "team"}}
			v := &revoker{}
			s := activate.New(r, r, v, func() time.Time { return now }, time.Minute)
			err := s.Activate(t.Context(), tc.p, "a")
			require.ErrorIs(t, err, tc.err)
			if tc.err != nil {
				require.Zero(t, r.calls)
				require.Zero(t, v.calls)
			} else {
				require.Equal(t, 1, r.calls)
				require.Equal(t, 1, v.calls)
				require.Equal(t, now.Add(time.Minute), r.deadline)
			}
		})
	}
}
func TestServiceDoesNotRevokeOnTransactionFailure(t *testing.T) {
	failure := errors.New("transaction rolled back")
	r := &repository{assignment: campaign.Assignment{ID: "a", CampaignID: "camp", TeamID: "team", RedTeamID: "team"}, err: failure}
	v := &revoker{}
	s := activate.New(r, r, v, time.Now, 0)
	err := s.Activate(t.Context(), identity.Principal{SubjectID: "user", Kind: identity.User, CampaignID: "camp", TeamID: "team"}, "a")
	require.ErrorIs(t, err, failure)
	require.Zero(t, v.calls)
}

type scopeCheckedAssignment struct {
	*repository
	owned *bool
	t     *testing.T
}

func (r scopeCheckedAssignment) GetAssignment(ctx context.Context, id string) (campaign.Assignment, error) {
	require.True(r.t, *r.owned, "activation mutable read must happen inside team scope")
	return r.repository.GetAssignment(ctx, id)
}
func TestActivationReadsAndWritesInsideParticipantScope(t *testing.T) {
	owned := false
	r := &repository{assignment: campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", RedTeamID: "t"}}
	c := coordination.Func(func(ctx context.Context, id string, fn func(context.Context) error) error {
		require.Equal(t, "a", id)
		owned = true
		defer func() { owned = false }()
		return fn(ctx)
	})
	service := activate.New(scopeCheckedAssignment{r, &owned, t}, r, nil, time.Now, time.Minute).CoordinateWith(c)
	require.NoError(t, service.Activate(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "u", CampaignID: "c", TeamID: "t"}, "a"))
	require.Equal(t, 1, r.calls)
}

func TestActivationUsesFinalizedRedSeatNotLegacyAssignmentTeam(t *testing.T) {
	r := &repository{assignment: campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "legacy", RedTeamID: "red"}}
	service := activate.New(r, r, nil, time.Now, time.Minute)
	err := service.Activate(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "u", CampaignID: "c", TeamID: "red"}, "a")
	require.NoError(t, err)
	require.Equal(t, 1, r.calls)
}

func TestActivationIdentifiesUnavailableEnvironmentAfterAuthorization(t *testing.T) {
	for _, retired := range []bool{false, true} {
		r := &repository{assignment: campaign.Assignment{ID: "a", CampaignID: "c", RedTeamID: "red", AdminPaused: !retired, Retired: retired}}
		s := activate.New(r, r, nil, time.Now, time.Minute)
		p := identity.Principal{Kind: identity.User, SubjectID: "u", CampaignID: "c", TeamID: "red"}
		err := s.Activate(t.Context(), p, "a")
		want := error(activate.ErrPaused)
		if retired {
			want = activate.ErrRetired
		}
		require.ErrorIs(t, err, want)
		require.ErrorIs(t, err, activate.ErrUnavailable)
		require.Zero(t, r.calls)
		p.TeamID = "other"
		require.ErrorIs(t, s.Activate(t.Context(), p, "a"), identity.ErrForbidden, "specific status must not be disclosed to other teams")
	}
}

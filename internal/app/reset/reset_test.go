package reset_test

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/app/coordination"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/reset"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

type fakeStore struct {
	assignment campaign.Assignment
	version    int64
	allow      bool
	deadline   time.Time
}

func (s *fakeStore) AssignmentForReset(context.Context, string) (campaign.Assignment, int64, error) {
	return s.assignment, s.version, nil
}

func (s *fakeStore) CommitReset(_ context.Context, _ string, expectedVersion int64, nextGeneration int, readyDeadlineAt time.Time) (bool, error) {
	if !s.allow || expectedVersion != s.version {
		return false, nil
	}
	s.assignment.Generation = nextGeneration
	s.assignment.Outcome = nil
	s.assignment.FailureClass = ""
	s.assignment.FailureMessage = ""
	s.assignment.ReadyDeadlineAt = readyDeadlineAt
	s.deadline = readyDeadlineAt
	s.version++
	return true, nil
}

func TestResetAdvancesAndRearmsAssignment(t *testing.T) {
	now := time.Date(2026, 9, 8, 12, 0, 0, 0, time.UTC)
	ready := campaign.OutcomeReady
	store := &fakeStore{
		assignment: campaign.Assignment{
			ID: "assign-1", Generation: 2, Outcome: &ready,
			FailureClass: campaign.FailureAssertionFailed, FailureMessage: "old failure",
			ReadyDeadlineAt: now.Add(-time.Minute),
		},
		version: 7,
		allow:   true,
	}

	next, err := reset.New(store, store, reset.ClockFunc(func() time.Time { return now }), 30*time.Minute).CoordinateWith(coordination.NewKeyed(), reset.PendingWorkFunc(func(context.Context, string) (bool, error) { return false, nil })).Reset(context.Background(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.NoError(t, err)
	require.Equal(t, 3, next)
	require.Equal(t, 3, store.assignment.Generation)
	require.Nil(t, store.assignment.Outcome)
	require.Empty(t, store.assignment.FailureClass)
	require.Empty(t, store.assignment.FailureMessage)
	require.Equal(t, now.Add(30*time.Minute), store.deadline)
}

func TestResetReportsLostCAS(t *testing.T) {
	store := &fakeStore{assignment: campaign.Assignment{ID: "assign-1"}}
	_, err := reset.New(store, store, reset.ClockFunc(time.Now), 30*time.Minute).CoordinateWith(coordination.NewKeyed(), reset.PendingWorkFunc(func(context.Context, string) (bool, error) { return false, nil })).Reset(context.Background(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "assign-1")
	require.ErrorIs(t, err, reset.ErrConflict)
}

type scopeResetReader struct {
	*fakeStore
	owned *bool
	t     *testing.T
}

func (s scopeResetReader) AssignmentForReset(ctx context.Context, id string) (campaign.Assignment, int64, error) {
	require.True(s.t, *s.owned, "reset mutable read must happen inside team scope")
	return s.fakeStore.AssignmentForReset(ctx, id)
}
func TestResetReadsInsideParticipantScope(t *testing.T) {
	owned := false
	store := &fakeStore{assignment: campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t"}, allow: true}
	c := coordination.Func(func(ctx context.Context, id string, fn func(context.Context) error) error {
		require.Equal(t, "a", id)
		owned = true
		defer func() { owned = false }()
		return fn(ctx)
	})
	u := reset.New(scopeResetReader{store, &owned, t}, store, reset.ClockFunc(time.Now), time.Minute).CoordinateWith(c, reset.PendingWorkFunc(func(context.Context, string) (bool, error) { return false, nil }))
	generation, err := u.Reset(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "u", Role: "admin"}, "a")
	require.NoError(t, err)
	require.Equal(t, 1, generation)
}

func TestResetRejectsPendingWorkAndMissingGuard(t *testing.T) {
	for _, guard := range []reset.PendingWork{nil, reset.PendingWorkFunc(func(context.Context, string) (bool, error) { return true, nil })} {
		store := &fakeStore{assignment: campaign.Assignment{ID: "a", Generation: 3}, allow: true}
		c := coordination.Func(func(ctx context.Context, _ string, fn func(context.Context) error) error { return fn(ctx) })
		u := reset.New(store, store, reset.ClockFunc(time.Now), time.Minute).CoordinateWith(c, guard)
		_, err := u.Reset(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "u", Role: "admin"}, "a")
		require.ErrorIs(t, err, reset.ErrConflict)
		require.Equal(t, 3, store.assignment.Generation)
	}
}

func TestUnconfiguredResetCannotBypassJournal(t *testing.T) {
	store := &fakeStore{assignment: campaign.Assignment{ID: "a", Generation: 3}, allow: true}
	_, err := reset.New(store, store, reset.ClockFunc(time.Now), time.Minute).Reset(t.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}, "a")
	require.ErrorIs(t, err, reset.ErrConflict)
	require.Equal(t, 3, store.assignment.Generation)
}

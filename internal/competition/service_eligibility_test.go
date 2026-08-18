package competition

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type eligibilityStore struct {
	CompetitionLifecycleStore
	competition Competition
	challenges  []Challenge
	updated     bool
	freezeInput []Challenge
}

func (s *eligibilityStore) GetCompetition(context.Context, string) (Competition, error) {
	return s.competition, nil
}
func (s *eligibilityStore) ListCompetitionChallenges(context.Context, string) ([]Challenge, error) {
	return append([]Challenge(nil), s.challenges...), nil
}
func (s *eligibilityStore) FreezeCompetition(_ context.Context, competition Competition, _ int64, challenges []Challenge) error {
	if !slices.Equal(s.challenges, challenges) {
		return ErrVersionConflict
	}
	s.competition = competition
	s.updated = true
	s.freezeInput = append([]Challenge(nil), challenges...)
	return nil
}

type revisionEligibilityFake struct {
	eligible map[string]bool
	calls    []string
	onCheck  func()
}

func (f *revisionEligibilityFake) IsCompetitionEligibleRevision(_ context.Context, revisionID string) (bool, error) {
	f.calls = append(f.calls, revisionID)
	if f.onCheck != nil {
		f.onCheck()
		f.onCheck = nil
	}
	return f.eligible[revisionID], nil
}

func TestFreezeRejectsMembershipChangedAfterEligibilityCheck(t *testing.T) {
	now := time.Date(2026, time.August, 18, 15, 0, 0, 0, time.UTC)
	competition, err := NewCompetition("pilot", "Pilot", now)
	require.NoError(t, err)
	store := &eligibilityStore{competition: competition, challenges: []Challenge{{ID: "challenge-a", RevisionID: "revision-a"}}}
	eligibility := &revisionEligibilityFake{eligible: map[string]bool{"revision-a": true}, onCheck: func() {
		store.challenges = append(store.challenges, Challenge{ID: "legacy", RevisionID: "legacy-revision"})
	}}
	service := &Service{Store: store, Revisions: eligibility, Now: func() time.Time { return now.Add(time.Minute) }}

	_, err = service.Freeze(context.Background(), competition.ID, competition.Version)
	require.ErrorIs(t, err, ErrVersionConflict)
	require.False(t, store.updated)
}

func TestFreezeRejectsCompetitionIneligibleChallengeRevision(t *testing.T) {
	now := time.Date(2026, time.August, 18, 15, 0, 0, 0, time.UTC)
	competition, err := NewCompetition("pilot", "Pilot", now)
	require.NoError(t, err)
	store := &eligibilityStore{competition: competition, challenges: []Challenge{{ID: "challenge", RevisionID: "legacy-revision"}}}
	eligibility := &revisionEligibilityFake{eligible: map[string]bool{"legacy-revision": false}}
	service := &Service{Store: store, Revisions: eligibility, Now: func() time.Time { return now.Add(time.Minute) }}

	_, err = service.Freeze(context.Background(), competition.ID, competition.Version)
	require.ErrorIs(t, err, ErrInvalidCompetitionResource)
	require.False(t, store.updated)
	require.Equal(t, []string{"legacy-revision"}, eligibility.calls)
}

func TestFreezeFailsClosedWithoutRevisionEligibility(t *testing.T) {
	now := time.Date(2026, time.August, 18, 15, 0, 0, 0, time.UTC)
	competition, err := NewCompetition("pilot", "Pilot", now)
	require.NoError(t, err)
	store := &eligibilityStore{competition: competition, challenges: []Challenge{{ID: "challenge", RevisionID: "revision"}}}
	service := &Service{Store: store, Now: func() time.Time { return now.Add(time.Minute) }}

	_, err = service.Freeze(context.Background(), competition.ID, competition.Version)
	require.ErrorIs(t, err, ErrInvalidCompetitionResource)
	require.False(t, store.updated)
}

func TestFreezeAcceptsOnlyEligibleChallengeRevisions(t *testing.T) {
	now := time.Date(2026, time.August, 18, 15, 0, 0, 0, time.UTC)
	competition, err := NewCompetition("pilot", "Pilot", now)
	require.NoError(t, err)
	store := &eligibilityStore{competition: competition, challenges: []Challenge{{ID: "challenge-a", RevisionID: "revision-a"}, {ID: "challenge-b", RevisionID: "revision-b"}}}
	eligibility := &revisionEligibilityFake{eligible: map[string]bool{"revision-a": true, "revision-b": true}}
	service := &Service{Store: store, Revisions: eligibility, Now: func() time.Time { return now.Add(time.Minute) }}

	frozen, err := service.Freeze(context.Background(), competition.ID, competition.Version)
	require.NoError(t, err)
	require.Equal(t, CompetitionFrozen, frozen.State)
	require.True(t, store.updated)
	require.Equal(t, []string{"revision-a", "revision-b"}, eligibility.calls)
}

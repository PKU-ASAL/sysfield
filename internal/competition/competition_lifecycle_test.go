package competition

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCompetitionLifecycleRequiresPreflightAndCompletePreparation(t *testing.T) {
	now := time.Date(2026, 8, 18, 1, 0, 0, 0, time.UTC)
	c, err := NewCompetition("trial", "Trial", now)
	require.NoError(t, err)
	require.ErrorIs(t, c.BeginPreparation(false, now), ErrCompetitionTransition)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.ErrorIs(t, c.BeginPreparation(false, now.Add(2*time.Minute)), ErrCompetitionNotPreflight)
	require.NoError(t, c.BeginPreparation(true, now.Add(2*time.Minute)))
	require.ErrorIs(t, c.MarkReady(3, 4, now.Add(3*time.Minute)), ErrCompetitionNotReady)
	require.NoError(t, c.MarkReady(4, 4, now.Add(3*time.Minute)))
	require.NoError(t, c.Open(now.Add(4*time.Minute)))
	require.NoError(t, c.End(now.Add(5*time.Minute)))
	require.NotNil(t, c.RetainUntil)
	require.Equal(t, now.Add(5*time.Minute).Add(90*24*time.Hour), *c.RetainUntil)
	require.ErrorIs(t, c.Archive(false, now.Add(6*time.Minute)), ErrCompetitionStillRunning)
	require.NoError(t, c.Archive(true, now.Add(6*time.Minute)))
	require.Equal(t, CompetitionArchived, c.State)
}

func TestPreparationItemIdentityIsDeterministicAndMatrixIsSorted(t *testing.T) {
	now := time.Now().UTC()
	a, err := NewPreparationItem("prep-1", "competition", 2, "team-b", "challenge-a", "sandbox-b", 1, now)
	require.NoError(t, err)
	b, err := NewPreparationItem("prep-1", "competition", 2, "team-a", "challenge-a", "sandbox-a", 1, now)
	require.NoError(t, err)
	require.Equal(t, "competition-v2:team-b:challenge-a", a.ID)
	items := []PreparationItem{a, b}
	SortItems(items)
	require.Equal(t, b.ID, items[0].ID)
	require.Equal(t, a.ID, items[1].ID)
}

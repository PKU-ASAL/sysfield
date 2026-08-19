package competition

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestCompetitionAndPreparationAbortLifecycle(t *testing.T) {
	now := time.Date(2026, 8, 18, 10, 0, 0, 0, time.UTC)
	c, err := NewCompetition("competition-abort", "Abort", now)
	require.NoError(t, err)
	require.NoError(t, c.Freeze(now.Add(time.Minute)))
	require.NoError(t, c.BeginPreparation(true, now.Add(2*time.Minute)))
	p, err := NewPreparation("preparation-abort", c.ID, c.Version-1, 4, "preflight-abort", now.Add(2*time.Minute))
	require.NoError(t, err)
	require.NoError(t, p.Start(now.Add(3*time.Minute)))

	require.NoError(t, c.BeginAbort(now.Add(4*time.Minute)))
	require.NoError(t, p.BeginAbort(now.Add(4*time.Minute)))
	require.Equal(t, CompetitionAborting, c.State)
	require.Equal(t, PreparationAborting, p.State)
	require.NoError(t, c.CompleteAbort(now.Add(5*time.Minute)))
	require.NoError(t, p.CompleteAbort(now.Add(5*time.Minute)))
	require.Equal(t, CompetitionAborted, c.State)
	require.Equal(t, PreparationAborted, p.State)
}

func TestCompetitionAbortRejectsReadyRunningAndEnded(t *testing.T) {
	now := time.Date(2026, 8, 18, 10, 0, 0, 0, time.UTC)
	for _, state := range []CompetitionState{CompetitionReady, CompetitionRunning, CompetitionEnded, CompetitionArchived, CompetitionAborted} {
		c := Competition{ID: "competition", Name: "Competition", State: state, Version: 5, CreatedAt: now, UpdatedAt: now}
		require.ErrorIs(t, c.BeginAbort(now.Add(time.Minute)), ErrCompetitionTransition, "state %s", state)
		require.Equal(t, state, c.State)
		require.Equal(t, int64(5), c.Version)
	}
}

func TestAbortPreparationCommandValidationAndDigest(t *testing.T) {
	now := time.Date(2026, 8, 18, 10, 0, 0, 0, time.UTC)
	command := AbortPreparationCommand{
		CompetitionID:              "competition-a",
		PreparationID:              "preparation-a",
		ExpectedCompetitionVersion: 4,
		ExpectedPreparationVersion: 2,
		Reason:                     "operator cancelled failed preparation",
		IdempotencyKey:             "abort-request-a",
		RequestedAt:                now,
	}
	require.NoError(t, command.Validate())
	digest, err := command.RequestDigest()
	require.NoError(t, err)
	require.Len(t, digest, 64)

	same := command
	same.RequestedAt = now.Add(time.Hour)
	sameDigest, err := same.RequestDigest()
	require.NoError(t, err)
	require.Equal(t, digest, sameDigest, "delivery time is not part of the idempotent request identity")

	changed := command
	changed.Reason = "a different reason"
	changedDigest, err := changed.RequestDigest()
	require.NoError(t, err)
	require.NotEqual(t, digest, changedDigest)

	invalid := command
	invalid.Reason = string(make([]byte, MaxAbortReasonBytes+1))
	require.ErrorIs(t, invalid.Validate(), ErrInvalidAbortRequest)
}

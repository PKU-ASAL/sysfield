package reconcile_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// TestNewFailureEventRejectsAnEmptyConditionsSnapshot is the structural guard
// behind property 4: the previous system's worst incident was ten hours of a
// stuck competition with failure_class and failure_message both NULL. The
// only constructor that can produce a failure event refuses to build one
// without a non-empty conditions snapshot, so that defect cannot recur here.
func TestNewFailureEventRejectsAnEmptyConditionsSnapshot(t *testing.T) {
	_, err := reconcile.NewFailureEvent("assign-1", time.Now(), "converging",
		campaign.FailureTimeout, "did not reach ready before deadline", nil)
	require.ErrorIs(t, err, reconcile.ErrEmptyConditionsSnapshot)

	_, err = reconcile.NewFailureEvent("assign-1", time.Now(), "converging",
		campaign.FailureTimeout, "did not reach ready before deadline", []campaign.Condition{})
	require.ErrorIs(t, err, reconcile.ErrEmptyConditionsSnapshot)
}

func TestNewFailureEventCarriesTheGivenConditions(t *testing.T) {
	occurredAt := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	conditions := []campaign.Condition{
		{Type: campaign.ConditionAsserted, Status: campaign.ConditionFalse, Message: "edge 不应能连到 core:5432"},
	}

	event, err := reconcile.NewFailureEvent("assign-1", occurredAt, "converging",
		campaign.FailureAssertionFailed, "edge 不应能连到 core:5432", conditions)
	require.NoError(t, err)

	require.Equal(t, "assign-1", event.AssignmentID)
	require.Equal(t, occurredAt, event.OccurredAt)
	require.Equal(t, reconcile.ActorReconciler, event.Actor)
	require.Equal(t, "converging", event.FromPhase)
	require.Equal(t, "failed", event.ToPhase)
	require.Equal(t, string(campaign.FailureAssertionFailed), event.Reason)
	require.Equal(t, "edge 不应能连到 core:5432", event.Message)
	require.Equal(t, conditions, event.Conditions)

	// The event must own its own copy: mutating the slice the caller passed in
	// after construction must not reach back into the event.
	conditions[0].Message = "mutated after construction"
	require.NotEqual(t, conditions[0].Message, event.Conditions[0].Message)
}

func TestNewReadyEventNeedsNoConditions(t *testing.T) {
	occurredAt := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	event := reconcile.NewReadyEvent("assign-1", occurredAt, "converging")

	require.Equal(t, "assign-1", event.AssignmentID)
	require.Equal(t, "converging", event.FromPhase)
	require.Equal(t, "ready", event.ToPhase)
	require.Equal(t, reconcile.ActorReconciler, event.Actor)
	require.Empty(t, event.Conditions)
}

func TestNewRebuildEventDescribesTheGenerationChange(t *testing.T) {
	event := reconcile.NewRebuildEvent("assign-1", time.Now(), 2)
	require.Equal(t, "failed", event.FromPhase)
	require.Equal(t, "converging", event.ToPhase)
	require.Contains(t, event.Message, "2")
}

func TestNewDestroyedEventMarksArchivalCleanup(t *testing.T) {
	event := reconcile.NewDestroyedEvent("assign-1", time.Now(), "ready")
	require.Equal(t, "archived", event.ToPhase)
	require.Equal(t, "ready", event.FromPhase)
}

package reconcile_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// TestNewFailureEventRejectsAnUninformativeFailure is the structural guard
// behind property 4. The previous system's worst incident was ten hours of a
// stuck competition with failure_class and failure_message both NULL and zero
// worker log lines — nobody could say why. Those two fields are the ones
// sysfield itself writes, so they are the ones it can actually guarantee.
func TestNewFailureEventRejectsAnUninformativeFailure(t *testing.T) {
	_, err := reconcile.NewFailureEvent("assign-1", time.Now(), "converging",
		"", "did not reach ready before deadline", false, nil)
	require.ErrorIs(t, err, reconcile.ErrUninformativeFailure)

	_, err = reconcile.NewFailureEvent("assign-1", time.Now(), "converging",
		campaign.FailureTimeout, "", false, nil)
	require.ErrorIs(t, err, reconcile.ErrUninformativeFailure)

	// Whitespace is not a message.
	_, err = reconcile.NewFailureEvent("assign-1", time.Now(), "converging",
		campaign.FailureTimeout, "   ", false, nil)
	require.ErrorIs(t, err, reconcile.ErrUninformativeFailure)
}

// TestNewFailureEventRejectsFabricatedConditions covers the opposite mistake:
// claiming nothing was observed while supplying conditions anyway. Conditions
// belong to sysbox; the ledger is append-only, so such a row could never be
// disentangled afterwards.
func TestNewFailureEventRejectsFabricatedConditions(t *testing.T) {
	_, err := reconcile.NewFailureEvent("assign-1", time.Now(), "gone",
		campaign.FailureTimeout, "did not reach ready before deadline", false,
		[]campaign.Condition{{Type: campaign.ConditionApplied, Status: campaign.ConditionTrue}})
	require.ErrorIs(t, err, reconcile.ErrFabricatedConditions)
}

// TestNewFailureEventRecordsAnAbsentObservationAsAFact covers the timeout that
// fires before the first apply ever lands. There is genuinely nothing to
// snapshot, and that absence is itself the diagnosis — recorded as
// Observed=false with no conditions, never as an invented condition sysbox
// never reported.
func TestNewFailureEventRecordsAnAbsentObservationAsAFact(t *testing.T) {
	event, err := reconcile.NewFailureEvent("assign-1", time.Now(), "gone",
		campaign.FailureTimeout, "did not reach ready before deadline", false, nil)
	require.NoError(t, err)

	require.False(t, event.Observed)
	require.Empty(t, event.Conditions)
	require.Equal(t, string(campaign.FailureTimeout), event.Reason)
	require.NotEmpty(t, event.Message)
}

// TestNewFailureEventAcceptsAnObservedTopologyWithNoConditions is the case
// that pushed this constructor's shape: sysbox does not always have conditions
// to report, especially early in convergence. That is not a defect and must
// not be dressed up as one — the honest record is "observed, nothing said".
func TestNewFailureEventAcceptsAnObservedTopologyWithNoConditions(t *testing.T) {
	event, err := reconcile.NewFailureEvent("assign-1", time.Now(), "converging",
		campaign.FailureTimeout, "did not reach ready before deadline", true, nil)
	require.NoError(t, err)

	require.True(t, event.Observed)
	require.Empty(t, event.Conditions)
}

func TestNewFailureEventCarriesTheGivenConditions(t *testing.T) {
	occurredAt := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	conditions := []campaign.Condition{
		{Type: campaign.ConditionAsserted, Status: campaign.ConditionFalse, Message: "edge 不应能连到 core:5432"},
	}

	event, err := reconcile.NewFailureEvent("assign-1", occurredAt, "converging",
		campaign.FailureAssertionFailed, "edge 不应能连到 core:5432", true, conditions)
	require.NoError(t, err)

	require.Equal(t, "assign-1", event.AssignmentID)
	require.Equal(t, occurredAt, event.OccurredAt)
	require.Equal(t, reconcile.ActorReconciler, event.Actor)
	require.Equal(t, "converging", event.FromPhase)
	require.Equal(t, "failed", event.ToPhase)
	require.Equal(t, string(campaign.FailureAssertionFailed), event.Reason)
	require.Equal(t, "edge 不应能连到 core:5432", event.Message)
	require.Equal(t, conditions, event.Conditions)
	require.True(t, event.Observed)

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
	event := reconcile.NewDestroyedEvent("assign-1", time.Now(), "ready", false)
	require.Equal(t, "archived", event.ToPhase)
	require.Equal(t, "ready", event.FromPhase)
	require.Equal(t, "archive_cleanup", event.Reason)
}

// Cleanup that relied on an authoritative absence must not read like a
// provider-confirmed release in the audit ledger.
func TestNewDestroyedEventMarksAbsentRelease(t *testing.T) {
	event := reconcile.NewDestroyedEvent("assign-1", time.Now(), "gone", true)
	require.Equal(t, "archive_cleanup_absent", event.Reason)
}

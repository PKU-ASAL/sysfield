package postgres_test

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"github.com/stretchr/testify/require"
)

// failedReleaseRow drives a release intent to the state the production
// incident left behind: the worker ran the Destroy and reported it failed.
func failedReleaseRow(t *testing.T, ctx context.Context, r interface {
	reconcile.RuntimeOperationStore
}, assignment, topology string, intent reconcile.RuntimeOperationIntent, revision int64) reconcile.RuntimeOperation {
	t.Helper()
	op, err := r.Ensure(ctx, assignment, 0, intent, topology, revision)
	require.NoError(t, err)
	require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusSubmitted, "run-1", "", ""))
	op, err = r.Load(ctx, op.ID)
	require.NoError(t, err)
	require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusFailed, "run-1", "action_uncertain", reconcile.ErrorClassUnknown))
	op, err = r.Load(ctx, op.ID)
	require.NoError(t, err)
	require.Equal(t, "action_uncertain", op.LastError)
	require.Equal(t, reconcile.ErrorClassUnknown, op.ErrorClass, "the diagnostic class is persisted with its code")
	return op
}

func TestFailedReleaseIsHandedToANewAttemptThatOwnsTheTopology(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	r := newReadFixture(pool).AssignmentRepository
	topology := "cf-retry-" + f.AssignmentID
	failed := failedReleaseRow(t, ctx, r, f.AssignmentID, topology, reconcile.RuntimeIntentSuspend, 1)
	require.Zero(t, failed.Retry)
	require.WithinDuration(t, time.Now(), failed.NextAttemptAt, 5*time.Second, "the failure time anchors the backoff")

	next, err := r.RetryFailedRelease(ctx, failed)
	require.NoError(t, err)
	require.NotEqual(t, failed.ID, next.ID)
	require.Equal(t, 1, next.Retry)
	require.Equal(t, reconcile.RuntimeStatusPending, next.Status)
	require.Empty(t, next.ExternalRef)
	require.Equal(t, reconcile.ReleaseAttemptKey(f.AssignmentID, 0, reconcile.RuntimeIntentSuspend, 1, 1), next.OperationKey)
	require.NotEqual(t, failed.OperationKey, next.OperationKey)
	require.Equal(t, topology, next.Topology)
	require.Equal(t, failed.Intent, next.Intent)
	require.Equal(t, failed.IntentRevision, next.IntentRevision)

	// The failed attempt stays as history and no longer holds the topology.
	old, err := r.Load(ctx, failed.ID)
	require.NoError(t, err)
	require.Equal(t, reconcile.RuntimeStatusHandedOff, old.Status)
	require.Equal(t, "run-1", old.ExternalRef)
	require.Equal(t, "action_uncertain", old.LastError)
	unfinished, err := r.FindUnfinished(ctx, topology)
	require.NoError(t, err)
	require.Equal(t, next.ID, unfinished.ID)
	latest, err := r.FindLatest(ctx, topology)
	require.NoError(t, err)
	require.Equal(t, next.ID, latest.ID)

	// The intent is still one intent: asking for it again finds the current
	// attempt instead of the superseded one or a duplicate.
	again, err := r.Ensure(ctx, f.AssignmentID, 0, reconcile.RuntimeIntentSuspend, topology, 1)
	require.NoError(t, err)
	require.Equal(t, next.ID, again.ID)

	// A stale caller cannot fork a second attempt.
	_, err = r.RetryFailedRelease(ctx, failed)
	require.ErrorIs(t, err, reconcile.ErrRuntimeOperationConflict)
	var rows int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignment_runtime_operations WHERE topology=$1`, topology).Scan(&rows))
	require.Equal(t, 2, rows)

	// The new attempt runs the ordinary release path to completion.
	require.NoError(t, r.Transition(ctx, next, reconcile.RuntimeStatusSubmitted, "run-2", "", ""))
	for _, status := range []reconcile.RuntimeOperationStatus{reconcile.RuntimeStatusDestroyed, reconcile.RuntimeStatusDeleting, reconcile.RuntimeStatusSucceeded} {
		current, err := r.Load(ctx, next.ID)
		require.NoError(t, err)
		require.NoError(t, r.Transition(ctx, current, status, "run-2", "", ""))
	}
	pending, err := r.HasPendingRuntime(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.False(t, pending, "a reset waits on neither the superseded attempt nor the finished one")
}

func TestRetryAppliesOnlyToAFailedRelease(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	r := newReadFixture(pool).AssignmentRepository
	topology := "cf-retry-guard-" + f.AssignmentID

	pending, err := r.Ensure(ctx, f.AssignmentID, 0, reconcile.RuntimeIntentSuspend, topology, 1)
	require.NoError(t, err)
	_, err = r.RetryFailedRelease(ctx, pending)
	require.ErrorIs(t, err, reconcile.ErrRuntimeOperationConflict, "only a failed attempt is replaced")
	require.NoError(t, r.Transition(ctx, pending, reconcile.RuntimeStatusSubmitted, "run-1", "", ""))
	running, err := r.Load(ctx, pending.ID)
	require.NoError(t, err)
	_, err = r.RetryFailedRelease(ctx, running)
	require.ErrorIs(t, err, reconcile.ErrRuntimeOperationConflict, "a run that may still be working is never duplicated")

	other := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	apply, err := r.EnsureApply(ctx, other.AssignmentID, 0, "cf-retry-apply-"+other.AssignmentID, 1, "sha256:rev", reconcile.ApplyInputDigest(nil), time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, r.Transition(ctx, apply, reconcile.RuntimeStatusSubmitted, "run", "", ""))
	apply, err = r.Load(ctx, apply.ID)
	require.NoError(t, err)
	require.NoError(t, r.Transition(ctx, apply, reconcile.RuntimeStatusApplyFailed, "run", "operation_failed", ""))
	apply, err = r.Load(ctx, apply.ID)
	require.NoError(t, err)
	_, err = r.RetryFailedRelease(ctx, apply)
	require.ErrorIs(t, err, reconcile.ErrRuntimeOperationConflict, "a failed apply is never retried in place")
}

// A failed release whose worker later reports the topology released moves on
// to metadata deletion without a new request.
func TestFailedReleaseMayMoveOnToMetadataDeletion(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	r := newReadFixture(pool).AssignmentRepository
	failed := failedReleaseRow(t, ctx, r, f.AssignmentID, "cf-released-"+f.AssignmentID, reconcile.RuntimeIntentArchive, 1)
	require.Error(t, r.Transition(ctx, failed, reconcile.RuntimeStatusSucceeded, "run-1", "", ""), "it cannot skip the confirmed deletion")
	require.NoError(t, r.Transition(ctx, failed, reconcile.RuntimeStatusDeleting, "run-1", "", ""))
	deleting, err := r.Load(ctx, failed.ID)
	require.NoError(t, err)
	require.NoError(t, r.Transition(ctx, deleting, reconcile.RuntimeStatusSucceeded, "run-1", "", ""))
}

// An apply the worker refused never ran under this request. It is handed to
// cleanup like a failed apply, and a reset does not wait on it afterwards.
func TestBlockedApplyIsHandedToCleanup(t *testing.T) {
	for _, admitted := range []bool{false, true} {
		name := "refused before any run"
		if admitted {
			name = "refused on resupply"
		}
		t.Run(name, func(t *testing.T) {
			pool := testPool(t)
			ctx := t.Context()
			f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
			r := newReadFixture(pool).AssignmentRepository
			op, err := r.EnsureApply(ctx, f.AssignmentID, 0, "cf-blocked-"+f.AssignmentID, 1, "sha256:rev", reconcile.ApplyInputDigest(nil), time.Now().Add(time.Hour))
			require.NoError(t, err)
			ref := ""
			if admitted {
				ref = "run"
				require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusSubmitted, ref, "", ""))
				op, err = r.Load(ctx, op.ID)
				require.NoError(t, err)
				require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusResupply, ref, "", ""))
				op, err = r.Load(ctx, op.ID)
				require.NoError(t, err)
			}
			require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusBlocked, ref, "apply_payload_conflict", ""))
			op, err = r.Load(ctx, op.ID)
			require.NoError(t, err)
			pending, err := r.HasPendingRuntime(ctx, f.AssignmentID)
			require.NoError(t, err)
			require.True(t, pending, "its topology is not released yet")

			_, err = pool.Exec(ctx, `UPDATE assignments SET generation=1,intent_revision=2 WHERE id=$1`, f.AssignmentID)
			require.NoError(t, err)
			cleanup, err := r.HandoffFailedApply(ctx, op, reconcile.RuntimeIntentRebuild, 2)
			require.NoError(t, err)
			require.Equal(t, op.Topology, cleanup.Topology)
			old, err := r.Load(ctx, op.ID)
			require.NoError(t, err)
			require.Equal(t, reconcile.RuntimeStatusHandedOff, old.Status)
			require.Equal(t, "apply_payload_conflict", old.LastError)

			require.NoError(t, r.Transition(ctx, cleanup, reconcile.RuntimeStatusSubmitted, "destroy", "", ""))
			for _, status := range []reconcile.RuntimeOperationStatus{reconcile.RuntimeStatusDestroyed, reconcile.RuntimeStatusDeleting, reconcile.RuntimeStatusSucceeded} {
				current, err := r.Load(ctx, cleanup.ID)
				require.NoError(t, err)
				require.NoError(t, r.Transition(ctx, current, status, "destroy", "", ""))
			}
			pending, err = r.HasPendingRuntime(ctx, f.AssignmentID)
			require.NoError(t, err)
			require.False(t, pending)
		})
	}
}

package postgres_test

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestApplyOperationImmutablePayloadAndTopologyOwnership(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	r := newReadFixture(pool).AssignmentRepository
	deadline := time.Now().UTC().Add(time.Hour).Truncate(time.Microsecond)
	digest := reconcile.ApplyInputDigest(map[string]string{"flag": "secret"})
	op, err := r.EnsureApply(ctx, f.AssignmentID, 0, "cf-"+f.AssignmentID, 1, "sha256:rev", digest, deadline)
	require.NoError(t, err)
	same, err := r.EnsureApply(ctx, f.AssignmentID, 0, op.Topology, 1, "sha256:rev", digest, deadline)
	require.NoError(t, err)
	require.Equal(t, op.ID, same.ID)
	_, err = r.EnsureApply(ctx, f.AssignmentID, 0, op.Topology, 1, "sha256:changed", digest, deadline)
	require.ErrorIs(t, err, reconcile.ErrRuntimeOperationConflict)
	_, err = r.Ensure(ctx, f.AssignmentID, 0, reconcile.RuntimeIntentSuspend, op.Topology, 2)
	require.ErrorIs(t, err, reconcile.ErrRuntimeOperationConflict)
	require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusSubmitted, "run", "", ""))
	op, err = r.Load(ctx, op.ID)
	require.NoError(t, err)
	require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusResupply, "run", "", ""))
	op, err = r.Load(ctx, op.ID)
	require.NoError(t, err)
	require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusSubmitted, "run", "", ""))
	op, err = r.Load(ctx, op.ID)
	require.NoError(t, err)
	require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusApplyFailed, "run", "provider operation failed", ""))
	_, err = r.Ensure(ctx, f.AssignmentID, 0, reconcile.RuntimeIntentRebuild, op.Topology, 2)
	require.ErrorIs(t, err, reconcile.ErrRuntimeOperationConflict)
	found, err := r.FindByOperationKey(ctx, op.OperationKey)
	require.NoError(t, err)
	require.Equal(t, reconcile.RuntimeStatusApplyFailed, found.Status)
}

func TestFailedApplyHandoffRequiresNewIntent(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	r := newReadFixture(pool).AssignmentRepository
	op, err := r.EnsureApply(ctx, f.AssignmentID, 0, "cf-"+f.AssignmentID, 1, "sha256:rev", reconcile.ApplyInputDigest(nil), time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusSubmitted, "run", "", ""))
	op, err = r.Load(ctx, op.ID)
	require.NoError(t, err)
	require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusApplyFailed, "run", "provider operation failed", ""))
	op, err = r.Load(ctx, op.ID)
	require.NoError(t, err)
	_, err = r.HandoffFailedApply(ctx, op, reconcile.RuntimeIntentRebuild, 1)
	require.ErrorIs(t, err, reconcile.ErrRuntimeOperationConflict)
	_, err = pool.Exec(ctx, `UPDATE assignments SET intent_revision=2,generation=1 WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	cleanup, err := r.HandoffFailedApply(ctx, op, reconcile.RuntimeIntentRebuild, 2)
	require.NoError(t, err)
	require.Equal(t, op.Topology, cleanup.Topology)
	old, err := r.Load(ctx, op.ID)
	require.NoError(t, err)
	require.Equal(t, reconcile.RuntimeStatusHandedOff, old.Status)
	require.Equal(t, "provider operation failed", old.LastError)
}

func TestFailedApplyHandoffUsesRetainedSuspensionRevision(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	r := newReadFixture(pool).AssignmentRepository
	op, err := r.EnsureApply(ctx, f.AssignmentID, 0, "cf-"+f.AssignmentID, 1, "sha256:rev", reconcile.ApplyInputDigest(nil), time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusSubmitted, "run", "", ""))
	op, err = r.Load(ctx, op.ID)
	require.NoError(t, err)
	require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusApplyFailed, "run", "provider operation failed", ""))
	op, err = r.Load(ctx, op.ID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET intent_revision=3,suspend_revision=2,suspend_pending=true WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	cleanup, err := r.HandoffFailedApply(ctx, op, reconcile.RuntimeIntentSuspend, 2)
	require.NoError(t, err)
	require.EqualValues(t, 2, cleanup.IntentRevision)
}
func TestApplyConflictJournalRetainsTopologyOwnership(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	r := newReadFixture(pool).AssignmentRepository
	op, err := r.EnsureApply(ctx, f.AssignmentID, 0, "cf-"+f.AssignmentID, 1, "sha256:rev", reconcile.ApplyInputDigest(nil), time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, r.Transition(ctx, op, reconcile.RuntimeStatusBlocked, "", "apply_payload_conflict", ""))
	loaded, err := r.FindUnfinished(ctx, op.Topology)
	require.NoError(t, err)
	require.Equal(t, reconcile.RuntimeStatusBlocked, loaded.Status)
	require.Empty(t, loaded.ExternalRef)
	_, err = r.Ensure(ctx, f.AssignmentID, 0, reconcile.RuntimeIntentArchive, op.Topology, 2)
	require.ErrorIs(t, err, reconcile.ErrRuntimeOperationConflict)
}

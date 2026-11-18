package postgres_test

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestRuntimeOperationIdentityAndCAS(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	repo := newReadFixture(pool).AssignmentRepository
	first, err := repo.Ensure(ctx, f.AssignmentID, 1, reconcile.RuntimeIntentSuspend, f.AssignmentID, 1)
	require.NoError(t, err)
	replay, err := repo.Ensure(ctx, f.AssignmentID, 1, reconcile.RuntimeIntentSuspend, f.AssignmentID, 1)
	require.NoError(t, err)
	require.Equal(t, first.ID, replay.ID)
	_, err = repo.Ensure(ctx, f.AssignmentID, 1, reconcile.RuntimeIntentSuspend, "cf-other", 1)
	require.ErrorIs(t, err, reconcile.ErrRuntimeOperationConflict)
	require.NoError(t, repo.Transition(ctx, first, reconcile.RuntimeStatusSubmitted, "run", "", ""))
	require.ErrorIs(t, repo.Transition(ctx, first, reconcile.RuntimeStatusSubmitted, "stale", "", ""), reconcile.ErrRuntimeOperationConflict)
	loaded, err := repo.Load(ctx, first.ID)
	require.NoError(t, err)
	require.Equal(t, "run", loaded.ExternalRef)
	_, err = repo.Ensure(ctx, f.AssignmentID, 1, reconcile.RuntimeIntentArchive, f.AssignmentID, 2)
	require.ErrorIs(t, err, reconcile.ErrRuntimeOperationConflict)
	pending, err := repo.FindUnfinished(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, first.ID, pending.ID)
	require.NoError(t, repo.RecordRetry(ctx, loaded, "request_interrupted"))
	loaded, err = repo.Load(ctx, first.ID)
	require.NoError(t, err)
	require.True(t, loaded.NextAttemptAt.After(time.Now()))
	require.Equal(t, "request_interrupted", loaded.LastError)
	for _, status := range []reconcile.RuntimeOperationStatus{reconcile.RuntimeStatusDestroyed, reconcile.RuntimeStatusDeleting, reconcile.RuntimeStatusSucceeded} {
		require.NoError(t, repo.Transition(ctx, loaded, status, "run", "", ""))
		loaded, err = repo.Load(ctx, first.ID)
		require.NoError(t, err)
	}
	pending, err = repo.FindUnfinished(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Nil(t, pending)
	next, err := repo.Ensure(ctx, f.AssignmentID, 1, reconcile.RuntimeIntentSuspend, f.AssignmentID, 2)
	require.NoError(t, err)
	require.NotEqual(t, first.ID, next.ID)
	require.NotEqual(t, first.OperationKey, next.OperationKey)
	require.Error(t, repo.Transition(ctx, next, reconcile.RuntimeStatusSucceeded, "run", "", ""))
}

func TestFindLatestUsesIntentOrderNotLastUpdate(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	repo := newReadFixture(pool).AssignmentRepository
	released, err := repo.Ensure(ctx, f.AssignmentID, 0, reconcile.RuntimeIntentSuspend, f.AssignmentID, 1)
	require.NoError(t, err)
	for _, status := range []reconcile.RuntimeOperationStatus{reconcile.RuntimeStatusSubmitted, reconcile.RuntimeStatusDestroyed, reconcile.RuntimeStatusDeleting, reconcile.RuntimeStatusSucceeded} {
		require.NoError(t, repo.Transition(ctx, released, status, "run-1", "", ""))
		released, err = repo.Load(ctx, released.ID)
		require.NoError(t, err)
	}
	current, err := repo.Ensure(ctx, f.AssignmentID, 0, reconcile.RuntimeIntentArchive, f.AssignmentID, 2)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignment_runtime_operations SET updated_at=now()+interval '1 hour' WHERE id=$1`, released.ID)
	require.NoError(t, err)
	latest, err := repo.FindLatest(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, current.ID, latest.ID, "a later row update cannot supersede a newer business intent")
}

func TestFindLatestBreaksSameRevisionTiesByCreation(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	repo := newReadFixture(pool).AssignmentRepository
	old, err := repo.Ensure(ctx, f.AssignmentID, 0, reconcile.RuntimeIntentSuspend, f.AssignmentID, 1)
	require.NoError(t, err)
	for _, status := range []reconcile.RuntimeOperationStatus{reconcile.RuntimeStatusSubmitted, reconcile.RuntimeStatusDestroyed, reconcile.RuntimeStatusDeleting, reconcile.RuntimeStatusSucceeded} {
		require.NoError(t, repo.Transition(ctx, old, status, "run-1", "", ""))
		old, err = repo.Load(ctx, old.ID)
		require.NoError(t, err)
	}
	current, err := repo.Ensure(ctx, f.AssignmentID, 0, reconcile.RuntimeIntentArchive, f.AssignmentID, 1)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignment_runtime_operations SET created_at=now()-interval '1 hour',updated_at=now()+interval '1 hour' WHERE id=$1`, old.ID)
	require.NoError(t, err)
	latest, err := repo.FindLatest(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, current.ID, latest.ID)
}

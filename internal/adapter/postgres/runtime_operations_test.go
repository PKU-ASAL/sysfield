package postgres_test

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestRuntimeOperationIdentityAndCAS(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	repo := newReadFixture(pool).AssignmentRepository
	first, err := repo.Ensure(ctx, f.AssignmentID, 1, reconcile.RuntimeIntentSuspend, "cf-test", 1)
	require.NoError(t, err)
	replay, err := repo.Ensure(ctx, f.AssignmentID, 1, reconcile.RuntimeIntentSuspend, "cf-test", 1)
	require.NoError(t, err)
	require.Equal(t, first.ID, replay.ID)
	_, err = repo.Ensure(ctx, f.AssignmentID, 1, reconcile.RuntimeIntentSuspend, "cf-other", 1)
	require.ErrorIs(t, err, reconcile.ErrRuntimeOperationConflict)
	require.NoError(t, repo.Transition(ctx, first, reconcile.RuntimeStatusSubmitted, "run", ""))
	require.ErrorIs(t, repo.Transition(ctx, first, reconcile.RuntimeStatusSubmitted, "stale", ""), reconcile.ErrRuntimeOperationConflict)
	loaded, err := repo.Load(ctx, first.ID)
	require.NoError(t, err)
	require.Equal(t, "run", loaded.ExternalRef)
	next, err := repo.Ensure(ctx, f.AssignmentID, 1, reconcile.RuntimeIntentSuspend, "cf-test", 2)
	require.NoError(t, err)
	require.NotEqual(t, first.ID, next.ID)
	require.NotEqual(t, first.OperationKey, next.OperationKey)
	require.Error(t, repo.Transition(ctx, next, reconcile.RuntimeStatusSucceeded, "run", ""))
}

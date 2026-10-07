package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/stretchr/testify/require"
)

func TestRuntimeOperationSurvivesReloadAndReusesKey(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	repo := newReadFixture(pool).AssignmentRepository
	first, err := repo.Ensure(ctx, f.AssignmentID, 4, reconcile.RuntimeIntentDestroy, "cf-test-4")
	require.NoError(t, err)
	require.Equal(t, "destroy:"+f.AssignmentID+":4", first.OperationKey)
	require.NoError(t, repo.Submitted(ctx, first.ID, "run-4"))
	reloaded, err := repo.Load(ctx, first.ID)
	require.NoError(t, err)
	require.Equal(t, "run-4", reloaded.ExternalRef)
	second, err := repo.Ensure(ctx, f.AssignmentID, 4, reconcile.RuntimeIntentDestroy, "cf-test-4")
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID)
	require.Equal(t, "run-4", second.ExternalRef)
}

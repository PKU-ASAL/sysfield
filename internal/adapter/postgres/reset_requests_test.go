package postgres_test

import (
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestResetRequestIsIdempotentAndCompletes(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour), true)
	store := postgres.NewAssignmentRepository(pool)
	p := identity.Principal{Kind: identity.User, SubjectID: "admin"}
	r, existing, err := store.Begin(ctx, f.AssignmentID, "same-key", p, 0)
	require.NoError(t, err)
	require.False(t, existing)
	r2, existing, err := store.Begin(ctx, f.AssignmentID, "same-key", p, 0)
	require.NoError(t, err)
	require.True(t, existing)
	require.Equal(t, r.ID, r2.ID)
	require.NoError(t, store.Complete(ctx, r.ID, 1, nil))
	var status string
	require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM reset_requests WHERE id=$1`, r.ID).Scan(&status))
	require.Equal(t, "succeeded", status)
}

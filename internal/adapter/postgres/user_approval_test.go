package postgres_test

import (
	"encoding/json"
	"testing"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/stretchr/testify/require"
)

func TestOIDCApprovalIsSeparateFromRole(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	store := postgres.NewIdentityRepository(pool)
	student := randomID(t, "student")
	user, err := store.LoginUser(ctx, "https://issuer.test", "subject-"+student, student, "Student", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	require.Equal(t, "contestant", user.Role)
	require.Equal(t, "pending", user.Status)
	admin, err := store.LoginUser(ctx, "https://issuer.test", "admin-"+student, "admin-"+student, "Admin", "", json.RawMessage(`{}`), "admin-"+student)
	require.NoError(t, err)
	require.Equal(t, "approved", admin.Status)
	require.NoError(t, store.SetUserStatus(ctx, user.ID, "approved", admin.ID))
	approved, err := store.SessionUser(ctx, user.ID)
	require.NoError(t, err)
	require.Equal(t, "approved", approved.Status)
	require.NoError(t, store.SetUserStatus(ctx, user.ID, "suspended", admin.ID))
	var auditCount int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM user_status_events WHERE user_id=$1`, user.ID).Scan(&auditCount))
	require.Equal(t, 2, auditCount)
}

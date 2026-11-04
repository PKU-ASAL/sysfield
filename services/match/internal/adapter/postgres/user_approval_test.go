package postgres_test

import (
	"encoding/json"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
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
	require.Equal(t, "approved", user.Status)
	_, err = pool.Exec(ctx, `UPDATE users SET status='pending' WHERE id=$1`, user.ID)
	require.NoError(t, err)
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

func TestTrustedOIDCDoesNotUnsuspendExistingAccount(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	s := postgres.NewIdentityRepository(pool)
	student := randomID(t, "student")
	u, err := s.LoginUser(ctx, "https://issuer.test", student, student, "Student", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	require.Equal(t, "approved", u.Status)
	_, err = pool.Exec(ctx, `UPDATE users SET status='suspended' WHERE id=$1`, u.ID)
	require.NoError(t, err)
	u, err = s.LoginUser(ctx, "https://issuer.test", student, student, "Student", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	require.Equal(t, "suspended", u.Status)
}

func TestSuspendedOIDCDoesNotConsumeAdministratorInvitation(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	s := postgres.NewIdentityRepository(pool)
	student := randomID(t, "student")
	u, err := s.LoginUser(ctx, "https://issuer.test", student, student, "Student", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	actor := randomID(t, "actor")
	admin, err := s.LoginUser(ctx, "https://issuer.test", actor, actor, "Admin", "", json.RawMessage(`{}`), actor)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE users SET status='suspended' WHERE id=$1`, u.ID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO admin_invites(issuer,student_id,invited_by_user_id) VALUES('https://issuer.test',$1,$2)`, student, admin.ID)
	require.NoError(t, err)
	u, err = s.LoginUser(ctx, "https://issuer.test", student, student, "Student", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	require.Equal(t, "suspended", u.Status)
	require.Equal(t, "contestant", u.Role)
	var status string
	require.NoError(t, pool.QueryRow(ctx, `SELECT status FROM admin_invites WHERE issuer='https://issuer.test' AND student_id=$1`, student).Scan(&status))
	require.Equal(t, "pending", status)
	require.NoError(t, s.SetUserStatus(ctx, u.ID, "approved", admin.ID))
	u, err = s.LoginUser(ctx, "https://issuer.test", student, student, "Student", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	require.Equal(t, "admin", u.Role)
}

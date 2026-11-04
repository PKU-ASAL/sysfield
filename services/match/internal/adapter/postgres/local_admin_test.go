package postgres_test

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"github.com/stretchr/testify/require"
)

func TestLocalAdminBootstrapPersistsAndDoesNotReset(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewLocalAdminStore(pool)
	name := randomID(t, "admin")
	first := "initial-password-long-enough"
	require.NoError(t, store.Bootstrap(ctx, name, first))
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id=(SELECT user_id FROM local_admin_credentials WHERE username=$1)", name)
	})
	user, err := store.Login(ctx, name, first)
	require.NoError(t, err)
	require.Equal(t, "super_admin", user.Role)
	require.Regexp(t, `^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`, user.ID)
	require.Empty(t, user.StudentID)
	require.NoError(t, store.Bootstrap(ctx, name, "different-startup-password"))
	require.NoError(t, store.Bootstrap(ctx, name, ""))
	_, err = store.Login(ctx, name, "different-startup-password")
	require.ErrorIs(t, err, query.ErrNotFound)
	_, err = store.Login(ctx, name, first)
	require.NoError(t, err)
}

func TestLocalAdminPasswordChangeRevokesSessions(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewLocalAdminStore(pool)
	name := randomID(t, "admin")
	require.NoError(t, store.Bootstrap(ctx, name, "initial-password-long-enough"))
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id=(SELECT user_id FROM local_admin_credentials WHERE username=$1)", name)
	})
	user, err := store.Login(ctx, name, "initial-password-long-enough")
	require.NoError(t, err)
	sessions := postgres.NewIdentityRepository(pool)
	require.NoError(t, sessions.SaveSession(ctx, browserauth.Session{TokenHash: randomID(t, "session"), User: user, Mode: "local", ExpiresAt: time.Now().Add(time.Hour)}))
	require.ErrorIs(t, store.ChangePassword(ctx, name, "incorrect-password", "replacement-password-long-enough"), query.ErrNotFound)
	require.NoError(t, store.ChangePassword(ctx, name, "initial-password-long-enough", "replacement-password-long-enough"))
	_, err = store.Login(ctx, name, "initial-password-long-enough")
	require.ErrorIs(t, err, query.ErrNotFound)
	_, err = store.Login(ctx, name, "replacement-password-long-enough")
	require.NoError(t, err)
	var count int
	require.NoError(t, pool.QueryRow(ctx, "SELECT count(*) FROM browser_sessions WHERE user_id=$1", user.ID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, store.ResetPassword(ctx, name, "operator-reset-password-long-enough"))
	_, err = store.Login(ctx, name, "replacement-password-long-enough")
	require.ErrorIs(t, err, query.ErrNotFound)
	_, err = store.Login(ctx, name, "operator-reset-password-long-enough")
	require.NoError(t, err)
}

func TestSessionModePersistsForAuthentication(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewLocalAdminStore(pool)
	name := randomID(t, "admin")
	require.NoError(t, store.Bootstrap(ctx, name, "initial-password-long-enough"))
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "DELETE FROM users WHERE id=(SELECT user_id FROM local_admin_credentials WHERE username=$1)", name)
	})
	user, err := store.Login(ctx, name, "initial-password-long-enough")
	require.NoError(t, err)
	hash := randomID(t, "local-session")
	require.NoError(t, postgres.NewIdentityRepository(pool).SaveSession(ctx, browserauth.Session{TokenHash: hash, User: user, Mode: "local", ExpiresAt: time.Now().Add(time.Hour)}))
	_, err = postgres.NewSecurityStore(pool).AuthenticateSession(ctx, "user", hash)
	require.Error(t, err)
	principal, err := postgres.NewSecurityStore(pool).WithMode("local").AuthenticateSession(ctx, "user", hash)
	require.NoError(t, err)
	require.Equal(t, "super_admin", principal.Role)
}

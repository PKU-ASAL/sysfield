package postgres_test

import (
	"context"
	"encoding/json"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestAdminInviteLoginRevoke(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	identities := postgres.NewIdentityRepository(pool)
	issuer := "https://issuer.example/" + randomID(t, "test")
	store := postgres.NewAdminStore(pool, issuer)
	by := randomID(t, "super")
	student := randomID(t, "invited")
	admin, err := identities.LoginUser(ctx, issuer, "super-subject", by, "Super", "", json.RawMessage(`{}`), by)
	require.NoError(t, err)
	var before, after int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&before))
	require.NoError(t, store.Invite(ctx, student, admin.ID))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&after))
	require.Equal(t, before, after, "pending invitation must not create an unverified user")
	user, err := identities.LoginUser(ctx, issuer, "invited-subject", student, "Test", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	require.Equal(t, "admin", user.Role)
	hash := randomID(t, "session")
	require.NoError(t, identities.SaveSession(ctx, postgres.AuthSession{TokenHash: hash, User: user, ExpiresAt: time.Now().Add(time.Hour)}))
	require.NoError(t, store.Revoke(ctx, student))
	_, err = identities.Session(ctx, hash)
	require.ErrorIs(t, err, postgres.ErrNotFound)
	user, err = identities.LoginUser(ctx, issuer, "invited-subject", student, "Test", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	require.Equal(t, "contestant", user.Role)
	require.Error(t, store.Revoke(ctx, by))
}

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
	store := postgres.NewAdminStore(pool)
	identities := postgres.NewIdentityRepository(pool)
	by := randomID(t, "super")
	student := randomID(t, "invited")
	_, err := pool.Exec(ctx, `INSERT INTO users(student_id,role) VALUES($1,'super_admin')`, by)
	require.NoError(t, err)
	require.NoError(t, store.Invite(ctx, student, by))
	user, err := identities.LoginUser(ctx, "https://issuer.example", student, student, "Test", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	require.Equal(t, "admin", user.Role)
	hash := randomID(t, "session")
	require.NoError(t, identities.SaveSession(ctx, postgres.AuthSession{TokenHash: hash, User: user, ExpiresAt: time.Now().Add(time.Hour)}))
	require.NoError(t, store.Revoke(ctx, student))
	_, err = identities.Session(ctx, hash)
	require.ErrorIs(t, err, postgres.ErrNotFound)
	user, err = identities.LoginUser(ctx, "https://issuer.example", student, student, "Test", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	require.Equal(t, "contestant", user.Role)
	require.Error(t, store.Revoke(ctx, by))
}

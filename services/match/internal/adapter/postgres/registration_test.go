package postgres_test

import (
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"github.com/stretchr/testify/require"
	"sync"
	"testing"
	"time"
)

func TestLocalRegistrationApprovalAndSingleUseInvitation(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	store := postgres.NewLocalAccountStore(pool)
	name := randomID(t, "player")
	user, err := store.Register(ctx, name, "long-test-password-123", "")
	require.NoError(t, err)
	require.Equal(t, "pending", user.Status)
	require.Equal(t, "contestant", user.Role)
	_, err = store.Register(ctx, name, "long-test-password-123", "")
	require.Error(t, err)
	login, err := store.Login(ctx, name, "long-test-password-123")
	require.NoError(t, err)
	require.Equal(t, user.ID, login.ID)
	adminName := randomID(t, "issuer")
	admin, err := postgres.NewIdentityRepository(pool).LoginUser(ctx, "https://issuer.test", adminName, adminName, "Admin", "", json.RawMessage(`{}`), adminName)
	require.NoError(t, err)
	code, err := store.IssueRegistrationInvite(ctx, admin.ID, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.NotEmpty(t, code)
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, n := range []string{randomID(t, "race"), randomID(t, "race")} {
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			u, e := store.Register(ctx, name, "long-test-password-123", code)
			if e == nil && u.Status != "approved" {
				t.Error("invited user not approved")
			}
			results <- e
		}(n)
	}
	wg.Wait()
	close(results)
	wins := 0
	for e := range results {
		if e == nil {
			wins++
		}
	}
	require.Equal(t, 1, wins)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM registration_invitations WHERE issued_by=$1 AND redeemed_by IS NOT NULL`, admin.ID).Scan(&count))
	require.Equal(t, 1, count)
	_, err = store.IssueRegistrationInvite(ctx, user.ID, time.Now().Add(time.Hour))
	require.Error(t, err)
	_, err = store.Register(ctx, randomID(t, "invalid"), "short", "")
	require.Error(t, err)
}

func TestRegistrationRejectsExpiredInvitationAndRevokesPasswordSessions(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	store := postgres.NewLocalAccountStore(pool)
	name := randomID(t, "issuer")
	admin, err := postgres.NewIdentityRepository(pool).LoginUser(ctx, "https://issuer.test", name, name, "Admin", "", json.RawMessage(`{}`), name)
	require.NoError(t, err)
	code, err := store.IssueRegistrationInvite(ctx, admin.ID, time.Now().Add(time.Hour))
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE registration_invitations SET expires_at=now()-interval '1 second' WHERE issued_by=$1`, admin.ID)
	require.NoError(t, err)
	_, err = store.Register(ctx, randomID(t, "expired"), "long-test-password-123", code)
	require.Error(t, err)
	code, err = store.IssueRegistrationInvite(ctx, admin.ID, time.Now().Add(time.Hour))
	require.NoError(t, err)
	player := randomID(t, "player")
	u, err := store.Register(ctx, player, "long-test-password-123", code)
	require.NoError(t, err)
	hash := randomID(t, "session")
	require.NoError(t, postgres.NewIdentityRepository(pool).SaveSession(ctx, browserauth.Session{TokenHash: hash, User: u, Mode: "password", ExpiresAt: time.Now().Add(time.Hour)}))
	for _, mode := range []string{"local", "oidc"} {
		_, err = postgres.NewSecurityStore(pool).WithMode(mode).AuthenticateSession(ctx, "user", hash)
		require.NoError(t, err)
	}
	require.NoError(t, store.ChangePassword(ctx, player, "long-test-password-123", "new-password-long-enough"))
	_, err = postgres.NewSecurityStore(pool).AuthenticateSession(ctx, "user", hash)
	require.Error(t, err)
	_, err = store.Login(ctx, player, "long-test-password-123")
	require.Error(t, err)
	_, err = store.Login(ctx, player, "new-password-long-enough")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE users SET status='suspended' WHERE id=$1`, u.ID)
	require.NoError(t, err)
	_, err = store.Login(ctx, player, "new-password-long-enough")
	require.Error(t, err)
}

package postgres_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestOAuthIdentityBindingAndRolePersistence(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewIdentityRepository(pool)
	student := randomID(t, "student")
	issuer := "https://issuer.example/" + student
	user, err := store.LoginUser(ctx, issuer, "subject", student, "Test", "", json.RawMessage(`{"role":"super_admin"}`), "")
	require.NoError(t, err)
	require.Equal(t, "contestant", user.Role)
	user, err = store.LoginUser(ctx, issuer, "subject", student, "Updated", "", json.RawMessage(`{}`), student)
	require.NoError(t, err)
	require.Equal(t, "super_admin", user.Role)
	user, err = store.LoginUser(ctx, issuer, "subject", student, "Updated", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	require.Equal(t, "super_admin", user.Role)
	_, err = store.LoginUser(ctx, issuer, "other-subject", student, "", "", json.RawMessage(`{}`), "")
	require.Error(t, err)
	other := randomID(t, "other")
	_, err = store.LoginUser(ctx, issuer, "subject", other, "", "", json.RawMessage(`{}`), other)
	require.Error(t, err)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE student_id=$1`, other).Scan(&count))
	require.Zero(t, count)
}
func TestOAuthFlowSessionAndMembershipPersistence(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewIdentityRepository(pool)
	student := randomID(t, "student")
	hash := randomID(t, "session")
	user, err := store.LoginUser(ctx, "https://issuer.example", student, student, "Test", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	flow := postgres.AuthFlow{StateHash: randomID(t, "state"), BrowserHash: "browser", Nonce: "nonce", Verifier: "verifier", ReturnTo: "/admin", ExpiresAt: time.Now().Add(time.Minute)}
	require.NoError(t, store.SaveFlow(ctx, flow))
	_, err = store.ConsumeFlow(ctx, flow.StateHash, "wrong")
	require.ErrorIs(t, err, postgres.ErrNotFound)
	consumed, err := store.ConsumeFlow(ctx, flow.StateHash, "browser")
	require.NoError(t, err)
	require.Equal(t, "verifier", consumed.Verifier)
	_, err = store.ConsumeFlow(ctx, flow.StateHash, "browser")
	require.ErrorIs(t, err, postgres.ErrNotFound)
	require.NoError(t, store.SaveSession(ctx, postgres.AuthSession{TokenHash: hash, User: user, ExpiresAt: time.Now().Add(time.Hour)}))
	require.ErrorIs(t, store.SelectMembership(ctx, hash, "foreign", "team"), postgres.ErrNotFound)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	_, err = pool.Exec(ctx, `UPDATE campaign_teams SET student_id=$1 WHERE campaign_id=$2 AND team_id=$3`, student, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	members, err := store.Memberships(ctx, student)
	require.NoError(t, err)
	require.Len(t, members, 1)
	require.Equal(t, f.TeamID, members[0].TeamID)
	require.NoError(t, store.SelectMembership(ctx, hash, f.CampaignID, f.TeamID))
	session, err := store.Session(ctx, hash)
	require.NoError(t, err)
	require.Equal(t, f.CampaignID, session.CampaignID)
	_, err = pool.Exec(ctx, `UPDATE users SET role='admin' WHERE student_id=$1`, student)
	require.NoError(t, err)
	session, err = store.Session(ctx, hash)
	require.NoError(t, err)
	require.Equal(t, "admin", session.User.Role)
	for i := 0; i < 10; i++ {
		allowed, err := store.AllowJoinAttempt(ctx, hash)
		require.NoError(t, err)
		require.True(t, allowed)
	}
	allowed, err := store.AllowJoinAttempt(ctx, hash)
	require.NoError(t, err)
	require.False(t, allowed)
	_, err = pool.Exec(ctx, `UPDATE oauth_sessions SET expires_at=now()-interval '1 second' WHERE token_hash=$1`, hash)
	require.NoError(t, err)
	_, err = store.Session(ctx, hash)
	require.ErrorIs(t, err, postgres.ErrNotFound)
	require.NoError(t, store.DeleteSession(ctx, hash))
}

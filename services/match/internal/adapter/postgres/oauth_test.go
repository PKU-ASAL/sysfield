package postgres_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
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
	require.Regexp(t, `^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$`, user.ID)
	firstID := user.ID
	user, err = store.LoginUser(ctx, issuer, "subject", student, "Updated", "", json.RawMessage(`{}`), student)
	require.NoError(t, err)
	require.Equal(t, firstID, user.ID)
	require.Equal(t, "contestant", user.Role, "a later bootstrap setting must not promote an existing identity")
	user, err = store.LoginUser(ctx, issuer, "subject", student, "Updated", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	require.Equal(t, firstID, user.ID)
	require.Equal(t, "contestant", user.Role)
	_, err = store.LoginUser(ctx, issuer, "other-subject", student, "", "", json.RawMessage(`{}`), "")
	require.Error(t, err)
	other := randomID(t, "other")
	_, err = store.LoginUser(ctx, issuer, "subject", other, "", "", json.RawMessage(`{}`), other)
	require.Error(t, err)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM oidc_identities WHERE issuer=$1 AND student_id=$2`, issuer, other).Scan(&count))
	require.Zero(t, count)
}

func TestSameStudentNumberFromAnotherIssuerNeverMergesUsers(t *testing.T) {
	pool := testPool(t)
	store := postgres.NewIdentityRepository(pool)
	student := randomID(t, "student")
	first, err := store.LoginUser(context.Background(), "https://issuer-one.test", "subject", student, "One", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	second, err := store.LoginUser(context.Background(), "https://issuer-two.test", "subject", student, "Two", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	require.NotEqual(t, first.ID, second.ID)
}

func TestOIDCDoesNotReassignLegacyUnownedTeam(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	fixture := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	issuer := "https://issuer.example/" + randomID(t, "issuer")
	student := randomID(t, "student")
	_, err := pool.Exec(ctx, `UPDATE campaign_teams SET invited_issuer=$1,invited_student_id=$2 WHERE campaign_id=$3 AND team_id=$4`, issuer, student, fixture.CampaignID, fixture.TeamID)
	require.NoError(t, err)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&count))
	before := count
	other, err := postgres.NewIdentityRepository(pool).LoginUser(ctx, issuer+"-wrong", "other", student, "Other", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	var member *string
	require.NoError(t, pool.QueryRow(ctx, `SELECT member_user_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2`, fixture.CampaignID, fixture.TeamID).Scan(&member))
	require.Nil(t, member)
	user, err := postgres.NewIdentityRepository(pool).LoginUser(ctx, issuer, "verified", student, "Test", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	require.NotEqual(t, other.ID, user.ID)
	require.NoError(t, pool.QueryRow(ctx, `SELECT member_user_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2`, fixture.CampaignID, fixture.TeamID).Scan(&member))
	require.Nil(t, member) // Migration binds historical teams explicitly; login never reassigns them.
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&count))
	require.Equal(t, before+2, count)
}
func TestOAuthFlowSessionAndMembershipPersistence(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewIdentityRepository(pool)
	student := randomID(t, "student")
	hash := randomID(t, "session")
	user, err := store.LoginUser(ctx, "https://issuer.example", student, student, "Test", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	flow := browserauth.Flow{StateHash: randomID(t, "state"), BrowserHash: "browser", Nonce: "nonce", Verifier: "verifier", ReturnTo: "/admin", ExpiresAt: time.Now().Add(time.Minute)}
	require.NoError(t, store.SaveFlow(ctx, flow))
	_, err = store.ConsumeFlow(ctx, flow.StateHash, "wrong")
	require.ErrorIs(t, err, query.ErrNotFound)
	consumed, err := store.ConsumeFlow(ctx, flow.StateHash, "browser")
	require.NoError(t, err)
	require.Equal(t, "verifier", consumed.Verifier)
	_, err = store.ConsumeFlow(ctx, flow.StateHash, "browser")
	require.ErrorIs(t, err, query.ErrNotFound)
	require.NoError(t, store.SaveSession(ctx, browserauth.Session{TokenHash: hash, User: user, ExpiresAt: time.Now().Add(time.Hour)}))
	require.ErrorIs(t, store.SelectMembership(ctx, hash, "foreign", "team"), query.ErrNotFound)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	_, err = pool.Exec(ctx, `UPDATE campaign_teams SET member_user_id=$1 WHERE campaign_id=$2 AND team_id=$3`, user.ID, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	members, err := store.Memberships(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, members, 1)
	require.Equal(t, f.TeamID, members[0].TeamID)
	require.NoError(t, store.SelectMembership(ctx, hash, f.CampaignID, f.TeamID))
	session, err := store.Session(ctx, hash)
	require.NoError(t, err)
	require.Equal(t, f.CampaignID, session.CampaignID)
	_, err = pool.Exec(ctx, `UPDATE users SET role='admin' WHERE id=$1`, user.ID)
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
	_, err = pool.Exec(ctx, `UPDATE browser_sessions SET expires_at=now()-interval '1 second' WHERE token_hash=$1`, hash)
	require.NoError(t, err)
	_, err = store.Session(ctx, hash)
	require.ErrorIs(t, err, query.ErrNotFound)
	require.NoError(t, store.DeleteSession(ctx, hash))
}

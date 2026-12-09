package postgres_test

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestInvitationActivationIsAtomicScopedAndRevocable(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "draft", time.Now().Add(time.Hour), true)
	_, err := pool.Exec(ctx, `UPDATE campaigns SET mode='adversarial',state='committed' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	store := postgres.NewTeamEnrollmentStore(pool)
	builder := buildcampaign.New(postgres.NewScenarioStore(pool), postgres.NewCampaignRepository(pool))
	service := enrollment.Invitations{Store: store, CreateTeam: func(ctx context.Context, input enrollment.TeamInput) (enrollment.TeamResult, error) {
		result, err := builder.AddTeam(ctx, []byte(strings.Repeat("k", 32)), buildcampaign.AddTeamInput{CampaignID: input.CampaignID, Name: input.Name, ContactEmail: input.Email, InvitationHash: input.InvitationHash, RequestKey: input.RequestKey, RequestDigest: input.RequestDigest})
		return enrollment.TeamResult{TeamID: result.TeamID, Created: result.Created}, err
	}}

	created, err := service.Create(ctx, f.CampaignID, "第一队", "aux@example.com", "batch-unique-001")
	require.NoError(t, err)
	require.True(t, created.Created)
	require.NotEmpty(t, created.Invitation)
	again, err := service.Create(ctx, f.CampaignID, "第一队", "aux@example.com", "batch-unique-001")
	require.NoError(t, err)
	require.Equal(t, created.TeamID, again.TeamID)
	require.Empty(t, again.Invitation)
	_, err = service.Create(ctx, f.CampaignID, "不同队名", "aux@example.com", "batch-unique-001")
	require.Error(t, err)
	var uid string
	var activated bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT t.member_user_id,u.activated_at IS NOT NULL FROM campaign_teams t JOIN users u ON u.id=t.member_user_id WHERE campaign_id=$1 AND team_id=$2`, f.CampaignID, created.TeamID).Scan(&uid, &activated))
	require.False(t, activated)
	var wg sync.WaitGroup
	activations := make(chan enrollment.Activated, 12)
	errs := make(chan error, 12)
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			activated, err := service.Activate(ctx, created.Invitation)
			activations <- activated
			errs <- err
		}()
	}
	wg.Wait()
	close(activations)
	close(errs)
	wins := 0
	for err := range errs {
		if err == nil {
			wins++
		} else {
			require.ErrorIs(t, err, enrollment.ErrInvitation)
		}
	}
	require.Equal(t, 1, wins)
	var activation enrollment.Activated
	for result := range activations {
		if result.TeamToken != "" {
			activation = result
		}
	}
	require.NotEmpty(t, activation.TeamToken)
	require.NotEmpty(t, activation.BrowserSession)
	require.LessOrEqual(t, time.Until(activation.SessionExpiresAt), 8*time.Hour)
	// A leaked team token never grants the account's unrelated administrative role.
	_, err = pool.Exec(ctx, `UPDATE users SET role='admin' WHERE id=$1`, uid)
	require.NoError(t, err)
	identities := postgres.NewIdentityRepository(pool)
	activationSession, err := identities.Session(ctx, enrollment.Digest(activation.BrowserSession))
	require.NoError(t, err)
	require.Equal(t, "contestant", activationSession.User.Role)
	require.Equal(t, f.CampaignID, activationSession.ScopeCampaignID)
	activationPrincipal, err := postgres.NewSecurityStore(pool).AuthenticateSession(ctx, "user", enrollment.Digest(activation.BrowserSession))
	require.NoError(t, err)
	require.False(t, activationPrincipal.IsAdmin())

	login, err := store.RedeemTeamToken(ctx, enrollment.Digest(activation.TeamToken), "scoped-"+created.TeamID)
	require.NoError(t, err)
	require.LessOrEqual(t, time.Until(login.ExpiresAt), 8*time.Hour)
	session, err := identities.Session(ctx, "scoped-"+created.TeamID)
	require.NoError(t, err)
	require.Equal(t, "contestant", session.User.Role)
	require.Equal(t, f.CampaignID, session.ScopeCampaignID)
	p, err := postgres.NewSecurityStore(pool).AuthenticateSession(ctx, "user", "scoped-"+created.TeamID)
	require.NoError(t, err)
	require.False(t, p.IsAdmin())
	require.Error(t, identities.SelectMembership(ctx, session.TokenHash, "another", "another"))
	// Reset uses a real administrator identity and revokes token and browser access.
	_, invite, err := service.Reset(ctx, f.CampaignID, created.TeamID, uid)
	require.NoError(t, err)
	require.NotEmpty(t, invite)
	_, err = store.RedeemTeamToken(ctx, enrollment.Digest(activation.TeamToken), "should-fail")
	require.Error(t, err)
	_, err = identities.Session(ctx, session.TokenHash)
	require.Error(t, err)
	_, err = identities.Session(ctx, activationSession.TokenHash)
	require.Error(t, err)
	reactivated, err := service.Activate(ctx, invite)
	require.NoError(t, err)
	require.NotEmpty(t, reactivated.TeamToken)
	require.NotEmpty(t, reactivated.BrowserSession)
}

func TestInvitationFailureRollsBackActivation(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "committed", time.Now().Add(time.Hour))
	var uid string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,status,activated_at) VALUES('pending','approved',NULL) RETURNING id`).Scan(&uid))
	_, err := pool.Exec(ctx, `UPDATE campaign_teams SET member_user_id=$3 WHERE campaign_id=$1 AND team_id=$2`, f.CampaignID, f.TeamID, uid)
	require.NoError(t, err)
	digest := enrollment.Digest("test-" + f.TeamID)
	_, err = pool.Exec(ctx, `INSERT INTO team_invitations(digest,campaign_id,team_id,expires_at) VALUES($1,$2,$3,now()+interval '1 hour')`, digest, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	// Force a token collision after consuming the invitation; all writes must roll back.
	_, err = pool.Exec(ctx, `INSERT INTO team_tokens(token_hash,campaign_id,team_id,issued_at,expires_at) VALUES($1,$2,$3,now(),now()+interval '1 hour')`, digest, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	_, err = postgres.NewTeamEnrollmentStore(pool).Activate(ctx, digest, digest, enrollment.Digest("new-session"))
	require.Error(t, err)
	var unused, notActivated bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT used_at IS NULL FROM team_invitations WHERE digest=$1`, digest).Scan(&unused))
	require.True(t, unused)
	require.NoError(t, pool.QueryRow(ctx, `SELECT activated_at IS NULL FROM users WHERE id=$1`, uid).Scan(&notActivated))
	require.True(t, notActivated)
	var sessions int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM browser_sessions WHERE user_id=$1`, uid).Scan(&sessions))
	require.Zero(t, sessions)
}

// A new activation invitation lives for the configured TTL and never past the campaign's close.
// claimTeam links a contestant to the seeded team, as creating the team does; resetting an invitation targets a
// team that already has a member account.
func claimTeam(t *testing.T, ctx context.Context, pool *pgxpool.Pool, f fixture) {
	t.Helper()
	var member string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('ttl team member','contestant','approved') RETURNING id`).Scan(&member))
	_, err := pool.Exec(ctx, `UPDATE campaign_teams SET member_user_id=$3 WHERE campaign_id=$1 AND team_id=$2`, f.CampaignID, f.TeamID, member)
	require.NoError(t, err)
}

func TestActivationInvitationHonoursTheConfiguredTTLAndTheCampaignClose(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "committed", time.Now().Add(time.Hour))
	var admin string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('ttl admin','admin','approved') RETURNING id`).Scan(&admin))
	claimTeam(t, ctx, pool, f)

	_, err := pool.Exec(ctx, `UPDATE campaigns SET window_close_at=now()+interval '100 hours' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	store := postgres.NewTeamEnrollmentStore(pool).WithInvitationTTL(72 * time.Hour)
	invitation, err := store.ResetInvitation(ctx, f.CampaignID, f.TeamID, strings.Repeat("a", 64), admin)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(72*time.Hour), invitation.ExpiresAt, 2*time.Minute,
		"a 72h TTL with a campaign closing in 100h must not be shortened")

	_, err = pool.Exec(ctx, `UPDATE campaigns SET window_close_at=now()+interval '2 hours' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	var closeAt time.Time
	require.NoError(t, pool.QueryRow(ctx, `SELECT window_close_at FROM campaigns WHERE id=$1`, f.CampaignID).Scan(&closeAt))
	capped, err := store.ResetInvitation(ctx, f.CampaignID, f.TeamID, strings.Repeat("b", 64), admin)
	require.NoError(t, err)
	require.WithinDuration(t, closeAt, capped.ExpiresAt, time.Second,
		"the campaign close caps every invitation, however long the TTL")
}

// A store without a TTL keeps the product default instead of falling back to the old hardcoded day.
func TestActivationInvitationDefaultsToThreeDays(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "committed", time.Now().Add(time.Hour))
	var admin string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('ttl default admin','admin','approved') RETURNING id`).Scan(&admin))
	claimTeam(t, ctx, pool, f)
	_, err := pool.Exec(ctx, `UPDATE campaigns SET window_close_at=now()+interval '100 hours' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	invitation, err := postgres.NewTeamEnrollmentStore(pool).ResetInvitation(ctx, f.CampaignID, f.TeamID, strings.Repeat("c", 64), admin)
	require.NoError(t, err)
	require.WithinDuration(t, time.Now().Add(72*time.Hour), invitation.ExpiresAt, 2*time.Minute)
}

package postgres_test

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
	"time"
)

func TestBatchInvitationsSelectedOnlyAndAtomic(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "committed", time.Now().Add(time.Hour))
	var admin string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('batch admin','admin','approved') RETURNING id`).Scan(&admin))
	for _, id := range []string{"a", "b", "c"} {
		var uid string
		require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status,activated_at) VALUES($1,'contestant','approved',NULL) RETURNING id`, id).Scan(&uid))
		_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name,member_user_id) VALUES($1,$2,$2,$3)`, f.CampaignID, id, uid)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `INSERT INTO team_invitations(digest,campaign_id,team_id,expires_at) VALUES($1,$2,$3,now()+interval '1 hour')`, enrollment.Digest(f.CampaignID+id), f.CampaignID, id)
		require.NoError(t, err)
	}
	store := postgres.NewTeamEnrollmentStore(pool)
	// Activated b retains its credential; c is not selected.
	_, err := pool.Exec(ctx, `UPDATE users SET activated_at=now() WHERE id=(SELECT member_user_id FROM campaign_teams WHERE campaign_id=$1 AND team_id='b')`, f.CampaignID)
	require.NoError(t, err)
	token := enrollment.Digest(f.CampaignID + "token")
	_, err = pool.Exec(ctx, `INSERT INTO team_tokens(campaign_id,team_id,token_hash,issued_at,expires_at) VALUES($1,'b',$2,now(),now()+interval '1 hour')`, f.CampaignID, token)
	require.NoError(t, err)
	result, err := enrollment.IssueBatch(ctx, store, f.CampaignID, admin, []string{"b", "a"})
	require.NoError(t, err)
	require.Len(t, result.Issued, 1)
	require.Equal(t, "a", result.Issued[0].TeamID)
	require.Len(t, result.Skipped, 1)
	require.Equal(t, "activated", result.Skipped[0].Reason)
	var valid bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT revoked_at IS NULL FROM team_tokens WHERE token_hash=$1`, token).Scan(&valid))
	require.True(t, valid)
	require.NoError(t, pool.QueryRow(ctx, `SELECT revoked_at IS NULL FROM team_invitations WHERE digest=$1`, enrollment.Digest(f.CampaignID+"c")).Scan(&valid))
	require.True(t, valid)
	first := enrollment.Digest(result.Issued[0].Invitation)
	require.NoError(t, pool.QueryRow(ctx, `SELECT revoked_at IS NULL FROM team_invitations WHERE digest=$1`, first).Scan(&valid))
	require.True(t, valid)
	_, err = enrollment.IssueBatch(ctx, store, f.CampaignID, admin, []string{"a", "foreign"})
	require.Error(t, err)
	require.NoError(t, pool.QueryRow(ctx, `SELECT revoked_at IS NULL FROM team_invitations WHERE digest=$1`, first).Scan(&valid))
	require.True(t, valid)
	// Force the final audit to fail; the previous invitation stays live.
	constraint := "batch_" + strings.ReplaceAll(f.CampaignID, "-", "_")
	_, err = pool.Exec(ctx, `ALTER TABLE team_identity_events ADD CONSTRAINT `+constraint+` CHECK (campaign_id <> '`+f.CampaignID+`' OR team_id <> 'c')`)
	require.NoError(t, err)
	defer pool.Exec(ctx, `ALTER TABLE team_identity_events DROP CONSTRAINT `+constraint)
	_, err = enrollment.IssueBatch(ctx, store, f.CampaignID, admin, []string{"a", "c"})
	require.Error(t, err)
	require.NoError(t, pool.QueryRow(ctx, `SELECT revoked_at IS NULL FROM team_invitations WHERE digest=$1`, first).Scan(&valid))
	require.True(t, valid)
}

func TestBatchInvitationsRechecksActivationAfterTeamLock(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "committed", time.Now().Add(time.Hour))
	var admin, uid string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('admin','admin','approved') RETURNING id`).Scan(&admin))
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status,activated_at) VALUES('player','contestant','approved',NULL) RETURNING id`).Scan(&uid))
	_, err := pool.Exec(ctx, `UPDATE campaign_teams SET member_user_id=$2 WHERE campaign_id=$1 AND team_id=$3`, f.CampaignID, uid, f.TeamID)
	require.NoError(t, err)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `SELECT team_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR UPDATE`, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	type result struct {
		value enrollment.BatchInvitations
		err   error
	}
	done := make(chan result, 1)
	go func() {
		v, e := enrollment.IssueBatch(ctx, postgres.NewTeamEnrollmentStore(pool), f.CampaignID, admin, []string{f.TeamID})
		done <- result{v, e}
	}()
	require.Eventually(t, func() bool {
		var waiting bool
		e := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE pid<>pg_backend_pid() AND wait_event_type='Lock' AND query LIKE '%FROM campaign_teams WHERE campaign_id=%FOR UPDATE%')`).Scan(&waiting)
		return e == nil && waiting
	}, 3*time.Second, 10*time.Millisecond)
	_, err = tx.Exec(ctx, `UPDATE users SET activated_at=now() WHERE id=$1`, uid)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))
	got := <-done
	require.NoError(t, got.err)
	require.Empty(t, got.value.Issued)
	require.Len(t, got.value.Skipped, 1)
	require.Equal(t, "activated", got.value.Skipped[0].Reason)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM team_invitations WHERE campaign_id=$1`, f.CampaignID).Scan(&count))
	require.Zero(t, count)
}

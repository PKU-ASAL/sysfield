package postgres_test

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	bscore "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/adjustedscoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestBScoreReplacementAndRewardRefresh(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	var uid string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('b admin','admin','approved') RETURNING id`).Scan(&uid))
	admin := identity.Principal{Kind: identity.User, SubjectID: uid, Role: "admin"}
	store := postgres.NewBScoreStore(pool)
	require.NoError(t, store.Configure(ctx, admin, f.CampaignID, bscore.Config{Publisher: "evaluator", AcceptUntil: time.Now().Add(2 * time.Hour)}))
	var event int64
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at) VALUES($1,$2,$2||':flag','flag',100,now()) RETURNING id`, f.CampaignID, f.AssignmentID).Scan(&event))
	_, err := pool.Exec(ctx, `INSERT INTO score_awards(event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,match_id,red_seat_id,awarded_at) SELECT $1,$2,$3,$4,$3||':flag','flag',100,m.id,s.id,now() FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id AND s.role='red' WHERE m.assignment_id=$3`, event, f.CampaignID, f.AssignmentID, f.TeamID)
	require.NoError(t, err)
	svc := credentials.New(postgres.NewSecurityStore(pool))
	_, raw, err := svc.Issue(ctx, admin, credentials.Token{Name: "evaluator", ExpiresAt: time.Now().Add(time.Hour), Principal: identity.Principal{Kind: identity.Service, SubjectID: "evaluator", Scopes: []string{"scoring:adjustment:write"}, Bounds: identity.Bounds{CampaignID: f.CampaignID}}})
	require.NoError(t, err)
	principal, err := svc.Authenticate(ctx, raw)
	require.NoError(t, err)
	row, err := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	cmd := bscore.Command{RequestID: "r1", AssignmentID: f.AssignmentID, RevisionID: row.Assignment.ScenarioRevisionID, Generation: row.Assignment.Generation, Version: 1, BPS: 500}
	_, err = store.Accept(ctx, principal, cmd)
	require.NoError(t, err)
	_, err = store.Accept(ctx, principal, cmd)
	require.NoError(t, err)
	cmd.RequestID = "r2"
	cmd.Version = 2
	cmd.BPS = 700
	_, err = store.Accept(ctx, principal, cmd)
	require.NoError(t, err)
	require.NoError(t, store.Tick(ctx, 20))
	snap, err := store.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, err)
	require.Len(t, snap.Targets, 1)
	require.EqualValues(t, 93, snap.Standings[0].Score)
	cmd.RequestID = "old"
	cmd.Version = 1
	_, err = store.Accept(ctx, principal, cmd)
	require.ErrorIs(t, err, bscore.ErrConflict)
	cmd.RequestID = "r3"
	cmd.Version = 3
	cmd.BPS = 0
	_, err = store.Accept(ctx, principal, cmd)
	require.NoError(t, err)
	require.NoError(t, store.Tick(ctx, 20))
	snap, err = store.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, err)
	require.EqualValues(t, 100, snap.Standings[0].Score)
	_, err = pool.Exec(ctx, `UPDATE assignments SET generation=generation+1 WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	require.NoError(t, store.Tick(ctx, 100))
	snap, err = store.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, err)
	require.Equal(t, row.Assignment.Generation+1, snap.Targets[0].Generation)

	// An objective command overrides the environment default for only that
	// objective; the existing flag remains at the environment's 0% ratio.
	_, err = pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"flag","value":100},{"name":"second","value":100}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	var secondEvent int64
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at) VALUES($1,$2,$2||':second','flag',100,now()) RETURNING id`, f.CampaignID, f.AssignmentID).Scan(&secondEvent))
	_, err = pool.Exec(ctx, `INSERT INTO score_awards(event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,match_id,red_seat_id,awarded_at) SELECT $1,$2,$3,$4,$3||':second','flag',100,m.id,s.id,now() FROM assignment_match_scope m JOIN match_seats s ON s.match_id=m.id AND s.role='red' WHERE m.assignment_id=$3`, secondEvent, f.CampaignID, f.AssignmentID, f.TeamID)
	require.NoError(t, err)
	cmd.RequestID = "objective"
	cmd.Generation = row.Assignment.Generation + 1
	cmd.Version = 1
	cmd.ObjectiveKey = "second"
	cmd.BPS = 2000
	_, err = store.Accept(ctx, principal, cmd)
	require.NoError(t, err)
	require.NoError(t, store.Tick(ctx, 100))
	snap, err = store.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, err)
	require.EqualValues(t, 180, snap.Standings[0].Score)
	require.Len(t, snap.Targets[0].Adjustments, 1)
	require.Equal(t, "second", snap.Targets[0].Adjustments[0].ObjectiveKey)
	require.Equal(t, 2000, snap.Targets[0].Adjustments[0].AppliedBPS)

	var original int
	require.NoError(t, pool.QueryRow(ctx, `SELECT awarded_score FROM score_awards WHERE event_id=$1`, event).Scan(&original))
	require.Equal(t, 100, original)
}

func TestBScoreConcurrentReplayAndFreshBasis(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	var uid string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role,status) VALUES('b race','admin','approved') RETURNING id`).Scan(&uid))
	admin := identity.Principal{Kind: identity.User, SubjectID: uid, Role: "admin"}
	s := postgres.NewBScoreStore(pool)
	require.NoError(t, s.Configure(ctx, admin, f.CampaignID, bscore.Config{Publisher: "race-" + f.CampaignID, AcceptUntil: time.Now().Add(2 * time.Hour)}))
	svc := credentials.New(postgres.NewSecurityStore(pool))
	token, raw, e := svc.Issue(ctx, admin, credentials.Token{Name: "race", ExpiresAt: time.Now().Add(time.Hour), Principal: identity.Principal{Kind: identity.Service, SubjectID: "race-" + f.CampaignID, Scopes: []string{"scoring:adjustment:write"}, Bounds: identity.Bounds{CampaignID: f.CampaignID}}})
	require.NoError(t, e)
	p, e := svc.Authenticate(ctx, raw)
	require.NoError(t, e)
	row, e := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, e)
	c := bscore.Command{RequestID: "same", AssignmentID: f.AssignmentID, RevisionID: row.Assignment.ScenarioRevisionID, Generation: row.Assignment.Generation, Version: 1, BPS: 1000}
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		go func() { _, err := s.Accept(ctx, p, c); errs <- err }()
	}
	for i := 0; i < 8; i++ {
		require.NoError(t, <-errs)
	}
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM bscore_commands WHERE campaign_id=$1`, f.CampaignID).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, s.Tick(ctx, 100))
	c.RequestID = "new"
	c.Version = 2
	c.BPS = 2000
	_, e = s.Accept(ctx, p, c)
	require.NoError(t, e)
	snap, e := s.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, e)
	require.Equal(t, 1000, snap.Targets[0].AppliedBPS)
	require.Equal(t, 2000, snap.Targets[0].BPS)
	require.Equal(t, "pending", snap.Targets[0].Status)
	require.NoError(t, svc.Revoke(ctx, admin, token.ID))
	_, e = s.Accept(ctx, p, c)
	require.ErrorIs(t, e, identity.ErrUnauthenticated)
	require.NoError(t, s.Tick(ctx, 100))
	_, e = pool.Exec(ctx, `UPDATE assignments SET score_included=false WHERE id=$1`, f.AssignmentID)
	require.NoError(t, e)
	require.NoError(t, s.Tick(ctx, 100))
	snap, e = s.Snapshot(ctx, admin, f.CampaignID, "", 50)
	require.NoError(t, e)
	require.Empty(t, snap.Targets)
}

package postgres_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/authorization"
	"github.com/pku-asal/cyberfield/internal/app/scoring"
	"github.com/pku-asal/cyberfield/internal/core/canary"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"github.com/pku-asal/cyberfield/migrations"
	"github.com/stretchr/testify/require"
)

func TestSubmissionHistoryOutcomesPaginationAndAuthorization(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	key := []byte("history-test-key")
	_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"private_checkpoint","value":100}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest) VALUES($1,0,'private_checkpoint','generation-v1',$2)`, f.AssignmentID, string(canary.ComputeDigest(key, canary.Value("private-value"))))
	require.NoError(t, err)
	service := scoring.New(postgres.NewScoringStore(pool), key)
	p := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	for i, value := range []string{"wrong", "private-value", "private-value"} {
		r, err := service.Submit(ctx, p, f.AssignmentID, value)
		require.NoError(t, err)
		require.Equal(t, []string{"incorrect", "correct", "already_solved"}[i], r.Status)
	}
	first, err := service.Submissions(ctx, p, f.AssignmentID, "")
	require.NoError(t, err)
	require.Len(t, first.Items, 3)
	require.Equal(t, "already_solved", first.Items[0].Status)
	require.Equal(t, 0, first.Items[0].ScoreDelta)
	require.Equal(t, 100, first.Items[1].ScoreDelta)
	require.Nil(t, first.Items[2].Checkpoint)
	require.Equal(t, 1, *first.Items[1].Checkpoint)
	raw, err := json.Marshal(first)
	require.NoError(t, err)
	for _, secret := range []string{"private-value", "private_checkpoint", "digest"} {
		require.NotContains(t, string(raw), secret)
	}
	// Equal timestamps exercise the stable ID tie-breaker across page boundaries.
	_, err = pool.Exec(ctx, `INSERT INTO flag_submissions(assignment_id,generation,status,score_delta,submitted_at) SELECT $1,0,'incorrect',0,'2090-01-01'::timestamptz FROM generate_series(1,23)`, f.AssignmentID)
	require.NoError(t, err)
	first, err = service.Submissions(ctx, p, f.AssignmentID, "")
	require.NoError(t, err)
	require.Len(t, first.Items, 20)
	require.NotEmpty(t, first.NextCursor)
	second, err := service.Submissions(ctx, p, f.AssignmentID, first.NextCursor)
	require.NoError(t, err)
	require.Len(t, second.Items, 6)
	require.Empty(t, second.NextCursor)
	ids := map[string]bool{}
	for _, item := range append(first.Items, second.Items...) {
		require.False(t, ids[item.ID])
		ids[item.ID] = true
	}
	_, err = service.Submissions(ctx, p, "other", first.NextCursor)
	require.ErrorIs(t, err, scoring.ErrInvalidCursor)
	agent := identity.Principal{Kind: identity.Service, SubjectID: "agent", TokenID: "history-agent", Scopes: []string{authorization.FlagSubmit}, Bounds: identity.Bounds{CampaignID: f.CampaignID, TeamID: f.TeamID, AssignmentID: f.AssignmentID, Generation: 1}}
	_, err = service.Submissions(ctx, agent, f.AssignmentID, "")
	require.ErrorIs(t, err, identity.ErrForbidden)
	p.TeamID = "foreign"
	_, err = service.Submissions(ctx, p, f.AssignmentID, "")
	require.ErrorIs(t, err, identity.ErrForbidden)
	p.TeamID = f.TeamID
	var userID string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name) VALUES('history member') RETURNING id`).Scan(&userID))
	_, err = pool.Exec(ctx, `UPDATE campaign_teams SET member_user_id=$1 WHERE campaign_id=$2 AND team_id=$3`, userID, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	p.Kind = identity.User
	p.SubjectID = userID
	_, err = service.Submissions(ctx, p, f.AssignmentID, "")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaign_teams SET member_user_id=NULL WHERE campaign_id=$1 AND team_id=$2`, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	_, err = service.Submissions(ctx, p, f.AssignmentID, first.NextCursor)
	require.ErrorIs(t, err, identity.ErrForbidden)
}

func TestSubmissionHistoryFailureRollsBackScoring(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	key := []byte("rollback-key")
	_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"flag","value":100}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest) VALUES($1,0,'flag','generation-v1',$2)`, f.AssignmentID, string(canary.ComputeDigest(key, canary.Value("correct"))))
	require.NoError(t, err)
	constraint := pgx.Identifier{randomID(t, "history_failure")}.Sanitize()
	// A fixture-specific constraint injects a write failure without affecting other assignments.
	_, err = pool.Exec(ctx, fmt.Sprintf(`ALTER TABLE flag_submissions ADD CONSTRAINT %s CHECK (assignment_id <> '%s') NOT VALID`, constraint, f.AssignmentID))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, e := pool.Exec(context.Background(), `ALTER TABLE flag_submissions DROP CONSTRAINT `+constraint)
		require.NoError(t, e)
	})
	service := scoring.New(postgres.NewScoringStore(pool), key)
	p := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	for _, value := range []string{"wrong", "correct"} {
		_, err = service.Submit(ctx, p, f.AssignmentID, value)
		require.Error(t, err)
	}
	for _, table := range []string{"scoring_events", "score_awards", "flag_submissions"} {
		var n int
		require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM `+table+` WHERE assignment_id=$1`, f.AssignmentID).Scan(&n))
		require.Zero(t, n)
	}
}

func TestSubmissionHistoryMigrationRecoversKnownResults(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	schema := pgx.Identifier{randomID(t, "backfill")}.Sanitize()
	_, err = tx.Exec(ctx, `CREATE SCHEMA `+schema+`; SET LOCAL search_path TO `+schema)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `CREATE TABLE assignments(id text PRIMARY KEY,canary_variable text);
 CREATE TABLE scoring_events(id bigint PRIMARY KEY,assignment_id text,scoring_key text,metadata jsonb,kind text,occurred_at timestamptz);
 CREATE TABLE score_awards(event_id bigint,awarded_score integer);
 INSERT INTO assignments VALUES('a','[{"name":"secret","value":100}]');
 INSERT INTO scoring_events VALUES(1,'a','a:secret','{"generation":2}','flag','2026-01-01'),(2,'a','a:secret','{}','flag','2026-01-02');
 INSERT INTO score_awards VALUES(1,100);`)
	require.NoError(t, err)
	migration, err := migrations.FS.ReadFile("028_flag_submissions.sql")
	require.NoError(t, err)
	_, err = tx.Exec(ctx, string(migration))
	require.NoError(t, err)
	var status string
	var delta, checkpoint int
	var generation *int
	err = tx.QueryRow(ctx, `SELECT status,score_delta,checkpoint,generation FROM flag_submissions ORDER BY submitted_at LIMIT 1`).Scan(&status, &delta, &checkpoint, &generation)
	require.NoError(t, err)
	require.Equal(t, "correct", status)
	require.Equal(t, 100, delta)
	require.Equal(t, 1, checkpoint)
	require.Equal(t, 2, *generation)
	err = tx.QueryRow(ctx, `SELECT status,score_delta,generation FROM flag_submissions ORDER BY submitted_at DESC LIMIT 1`).Scan(&status, &delta, &generation)
	require.NoError(t, err)
	require.Equal(t, "already_solved", status)
	require.Zero(t, delta)
	require.Nil(t, generation)
}

func TestAdminSubmissionHistoryIncludesCampaignContext(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `INSERT INTO flag_submissions(assignment_id,generation,checkpoint,status,score_delta) VALUES($1,0,1,'correct',100)`, f.AssignmentID)
	require.NoError(t, err)
	service := scoring.New(postgres.NewScoringStore(pool), nil)
	admin := identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}
	history, err := service.AdminSubmissions(ctx, admin, f.CampaignID, "")
	require.NoError(t, err)
	require.Len(t, history.Items, 1)
	require.Equal(t, f.TeamID, history.Items[0].TeamID)
	require.Equal(t, f.AssignmentID, history.Items[0].AssignmentID)
	require.Equal(t, f.RevisionID, history.Items[0].ScenarioRevision)
	require.Equal(t, "test scenario", history.Items[0].ScenarioName)
	_, err = service.AdminSubmissions(ctx, identity.Principal{Kind: identity.User, SubjectID: "contestant"}, f.CampaignID, "")
	require.ErrorIs(t, err, identity.ErrForbidden)
	_, err = service.AdminSubmissions(ctx, admin, "other-campaign", "")
	require.NoError(t, err)
}

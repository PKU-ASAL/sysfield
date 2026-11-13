package postgres_test

import (
	"encoding/json"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

func TestSubmissionHistoryPaginatesAndUsesAuditMigrationBoundary(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	var boundary time.Time
	require.NoError(t, pool.QueryRow(ctx, `SELECT applied_at FROM public.schema_migrations WHERE name='030_submission_audit.sql'`).Scan(&boundary))
	_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"internal:first"},{"name":"internal:second"}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	store := scoring.New(postgres.NewScoringStore(pool), nil)
	p := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	empty, err := store.Submissions(ctx, p, f.AssignmentID, "")
	require.NoError(t, err)
	require.Equal(t, boundary, empty.CompleteSince)
	_, err = pool.Exec(ctx, `INSERT INTO flag_submissions(campaign_id,team_id,subject_id,assignment_id,generation,input_digest,result,objective_key,score_delta,occurred_at)
 SELECT $1,$2,'fixture',$3,0,repeat('0',64),'already_solved','internal:second',0,$4 FROM generate_series(1,27)`, f.CampaignID, f.TeamID, f.AssignmentID, boundary.Add(time.Second))
	require.NoError(t, err)
	first, err := store.Submissions(ctx, p, f.AssignmentID, "")
	require.NoError(t, err)
	require.Len(t, first.Items, 20)
	require.NotEmpty(t, first.NextCursor)
	second, err := store.Submissions(ctx, p, f.AssignmentID, first.NextCursor)
	require.NoError(t, err)
	require.Len(t, second.Items, 7)
	require.Empty(t, second.NextCursor)
	seen := map[string]bool{}
	for _, item := range append(first.Items, second.Items...) {
		require.False(t, seen[item.ID])
		seen[item.ID] = true
		require.NotNil(t, item.Checkpoint)
		require.Equal(t, 2, *item.Checkpoint)
	}
	raw, err := json.Marshal(first)
	require.NoError(t, err)
	require.NotContains(t, string(raw), "internal:")
	require.NotContains(t, string(raw), "digest")
	p.TeamID = "another-team"
	_, err = store.Submissions(ctx, p, f.AssignmentID, first.NextCursor)
	require.ErrorIs(t, err, identity.ErrForbidden)
}

func TestSubmissionHistoryRecoversLegacyEventsWithoutInventingIncorrectAttempts(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"internal:legacy"}]' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at,metadata)
 SELECT $1,$2,$2||':internal:legacy','flag',100,applied_at-interval '1 second','{}'::jsonb FROM public.schema_migrations WHERE name='030_submission_audit.sql'`, f.CampaignID, f.AssignmentID)
	require.NoError(t, err)
	p := identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}
	history, err := scoring.New(postgres.NewScoringStore(pool), nil).Submissions(ctx, p, f.AssignmentID, "")
	require.NoError(t, err)
	require.Len(t, history.Items, 1)
	require.Equal(t, "already_solved", history.Items[0].Status)
	require.Zero(t, history.Items[0].ScoreDelta)
	require.Nil(t, history.Items[0].Generation)
	require.NotNil(t, history.Items[0].Checkpoint)
	require.Equal(t, 1, *history.Items[0].Checkpoint)
	require.True(t, history.Items[0].SubmittedAt.Before(history.CompleteSince))
	var eventID int64
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at,metadata)
 SELECT $1,$2,$2||':internal:legacy','flag',100,applied_at-interval '2 seconds','{"generation":0}'::jsonb FROM public.schema_migrations WHERE name='030_submission_audit.sql' RETURNING id`, f.CampaignID, f.AssignmentID).Scan(&eventID))
	_, err = pool.Exec(ctx, `INSERT INTO score_awards(event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,awarded_at,match_id,red_seat_id)
 SELECT $1,$2,$3,$4,$3||':internal:legacy','flag',100,now(),m.id,seat.id
 FROM assignment_match_scope m JOIN match_seats seat ON seat.match_id=m.id AND seat.role='red' WHERE m.assignment_id=$3`, eventID, f.CampaignID, f.AssignmentID, f.TeamID)
	require.NoError(t, err)
	history, err = scoring.New(postgres.NewScoringStore(pool), nil).Submissions(ctx, p, f.AssignmentID, "")
	require.NoError(t, err)
	require.Len(t, history.Items, 2)
	require.Equal(t, "correct", history.Items[1].Status)
	require.Equal(t, 100, history.Items[1].ScoreDelta)
	require.NotNil(t, history.Items[1].Generation)
	require.Zero(t, *history.Items[1].Generation)
}

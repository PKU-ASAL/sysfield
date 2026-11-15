package postgres_test

import (
	"context"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

type snapshotTraceKey struct{}
type snapshotTracer struct {
	queries     atomic.Int32
	afterRoster func()
}

func (t *snapshotTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	if strings.HasPrefix(d.SQL, "SELECT t.campaign_id") || strings.HasPrefix(d.SQL, "SELECT a.campaign_id") {
		t.queries.Add(1)
	}
	return context.WithValue(ctx, snapshotTraceKey{}, strings.HasPrefix(d.SQL, "SELECT t.campaign_id"))
}
func (t *snapshotTracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryEndData) {
	if roster, _ := ctx.Value(snapshotTraceKey{}).(bool); roster && d.Err == nil && t.afterRoster != nil {
		t.afterRoster()
	}
}

func TestScoreboardSnapshotKeepsRosterAndAwardsConsistent(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	var event int64
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at) VALUES($1,$2,$2||':flag','flag',100,now()) RETURNING id`, f.CampaignID, f.AssignmentID).Scan(&event))
	_, err := pool.Exec(ctx, `INSERT INTO score_awards(event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,awarded_at,match_id,red_seat_id)
 SELECT $1,$2,$3,$4,$3||':flag','flag',100,now(),m.id,seat.id FROM assignment_match_scope m JOIN match_seats seat ON seat.match_id=m.id AND seat.role='red' WHERE m.assignment_id=$3`, event, f.CampaignID, f.AssignmentID, f.TeamID)
	require.NoError(t, err)
	tr := &snapshotTracer{}
	tr.afterRoster = func() {
		tr.afterRoster = nil
		// A separate connection commits while the reader holds its MVCC snapshot.
		_, err := pool.Exec(ctx, `UPDATE campaign_teams SET name='renamed' WHERE campaign_id=$1`, f.CampaignID)
		require.NoError(t, err)
		_, err = pool.Exec(ctx, `UPDATE assignments SET score_included=false WHERE id=$1`, f.AssignmentID)
		require.NoError(t, err)
	}
	cfg, err := pgxpool.ParseConfig(os.Getenv(testDatabaseURLEnv))
	require.NoError(t, err)
	cfg.ConnConfig.Tracer = tr
	reader, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer reader.Close()
	store := postgres.NewScoringStore(reader)
	first, err := store.ScoreboardSnapshot(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Len(t, first.Teams, 1)
	require.Equal(t, "test team", first.Teams[0].TeamName)
	require.Len(t, first.Awards, 1)
	require.Equal(t, 100, first.Awards[0].Score)
	require.EqualValues(t, 2, tr.queries.Load())
	require.False(t, first.At.IsZero())
	next, err := store.ScoreboardSnapshot(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Equal(t, "renamed", next.Teams[0].TeamName)
	require.Empty(t, next.Awards)
	require.EqualValues(t, 4, tr.queries.Load())
}

func TestScoreboardSnapshotQueryCountDoesNotGrowWithTeams(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	tr := &snapshotTracer{}
	cfg, err := pgxpool.ParseConfig(os.Getenv(testDatabaseURLEnv))
	require.NoError(t, err)
	cfg.ConnConfig.Tracer = tr
	reader, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer reader.Close()
	for _, n := range []int{20, 200} {
		tx, err := pool.Begin(ctx)
		require.NoError(t, err)
		defer tx.Rollback(ctx)
		_, err = tx.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) SELECT $1,'zero-'||i,'Same name' FROM generate_series(1,$2::int) i ON CONFLICT DO NOTHING`, f.CampaignID, n)
		require.NoError(t, err)
		_, err = tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,red_team_id) SELECT $1||'-m-'||i,$1,'zero-'||i FROM generate_series(1,$2::int) i ON CONFLICT DO NOTHING`, f.CampaignID, n)
		require.NoError(t, err)
		_, err = tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) SELECT $1||'-s-'||i,$1||'-m-'||i,$1,'zero-'||i,'red' FROM generate_series(1,$2::int) i WHERE NOT EXISTS (SELECT 1 FROM match_seats WHERE id=$1||'-s-'||i)`, f.CampaignID, n)
		require.NoError(t, err)
		_, err = tx.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at)
 SELECT $1||'-a-'||i,$1,'zero-'||i,$3,$1||'-topo-'||i,'test',now()+interval '1 hour' FROM generate_series(1,$2::int) i ON CONFLICT DO NOTHING`, f.CampaignID, n, f.RevisionID)
		require.NoError(t, err)
		_, err = tx.Exec(ctx, `INSERT INTO match_environments(match_id,campaign_id,assignment_id,scenario_revision_id,ordinal)
 SELECT $1||'-m-'||i,$1,$1||'-a-'||i,$3,0 FROM generate_series(1,$2::int) i WHERE NOT EXISTS (SELECT 1 FROM match_environments WHERE assignment_id=$1||'-a-'||i)`, f.CampaignID, n, f.RevisionID)
		require.NoError(t, err)
		require.NoError(t, tx.Commit(ctx))
		tr.queries.Store(0)
		snapshot, err := postgres.NewScoringStore(reader).ScoreboardSnapshot(ctx, f.CampaignID)
		require.NoError(t, err)
		require.Len(t, snapshot.Teams, n+1)
		require.Empty(t, snapshot.Awards)
		require.EqualValues(t, 2, tr.queries.Load())
	}
}

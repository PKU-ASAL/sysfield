package postgres_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/migrations"
	"github.com/stretchr/testify/require"
	"os"
	"strings"
	"testing"
	"time"
)

func TestRedSeatMigrationRefusesUnboundAwardsWithoutChangingThem(t *testing.T) {
	dsn := os.Getenv(testDatabaseURLEnv)
	if dsn == "" {
		t.Skip("disposable database required")
	}
	ctx := t.Context()
	admin, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	defer admin.Close()
	name := strings.ReplaceAll(randomID(t, "red_seat_upgrade"), "-", "_")
	_, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize())
	require.NoError(t, err)
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	cfg.ConnConfig.Database = name
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer func() {
		db.Close()
		_, e := admin.Exec(context.Background(), "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
		require.NoError(t, e)
	}()
	_, err = db.Exec(ctx, `CREATE TABLE schema_migrations(name text PRIMARY KEY,checksum text NOT NULL,applied_at timestamptz NOT NULL DEFAULT now())`)
	require.NoError(t, err)
	entries, err := migrations.FS.ReadDir(".")
	require.NoError(t, err)
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() > "010_matches_and_seats.sql" {
			continue
		}
		raw, e := migrations.FS.ReadFile(entry.Name())
		require.NoError(t, e)
		_, e = db.Exec(ctx, string(raw))
		require.NoError(t, e)
		sum := sha256.Sum256(raw)
		_, e = db.Exec(ctx, `INSERT INTO schema_migrations(name,checksum) VALUES($1,$2)`, entry.Name(), hex.EncodeToString(sum[:]))
		require.NoError(t, e)
	}
	f := seedFixture(t, ctx, db, "open", time.Now().Add(time.Hour))
	var event int64
	require.NoError(t, db.QueryRow(ctx, `INSERT INTO scoring_events(campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at) VALUES($1,$2,'flag','flag',100,now()) RETURNING id`, f.CampaignID, f.AssignmentID).Scan(&event))
	_, err = db.Exec(ctx, `INSERT INTO score_awards(event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,awarded_at) VALUES($1,$2,$3,$4,'flag','flag',100,now())`, event, f.CampaignID, f.AssignmentID, f.TeamID)
	require.NoError(t, err)
	require.ErrorContains(t, postgres.Migrate(ctx, db), "red-seat scoring requires clean test score state")
	var unchanged bool
	require.NoError(t, db.QueryRow(ctx, `SELECT (SELECT count(*)=1 AND sum(awarded_score)=100 FROM score_awards) AND NOT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_name='score_awards' AND column_name='red_seat_id') AND NOT EXISTS(SELECT 1 FROM schema_migrations WHERE name='011_red_seat_awards.sql')`).Scan(&unchanged))
	require.True(t, unchanged)
}

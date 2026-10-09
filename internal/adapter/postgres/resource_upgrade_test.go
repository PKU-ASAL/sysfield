package postgres_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/migrations"
	"github.com/stretchr/testify/require"
)

// Each rehearsal owns a separate database. Never remove or downgrade the
// database supplied by the operator; it is used only to create this fixture.
func TestResourceExecutionUpgradeFrom005PreservesPendingIntent(t *testing.T) {
	dsn := os.Getenv(testDatabaseURLEnv)
	if dsn == "" {
		t.Skip("explicit disposable database required")
	}
	ctx := t.Context()
	cfg, err := pgxpool.ParseConfig(dsn)
	require.NoError(t, err)
	admin, err := pgxpool.NewWithConfig(ctx, cfg)
	require.NoError(t, err)
	defer admin.Close()
	database := strings.ReplaceAll(randomID(t, "resource_upgrade"), "-", "_")
	_, err = admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{database}.Sanitize())
	require.NoError(t, err)
	var fixtureDB *pgxpool.Pool
	defer func() {
		if fixtureDB != nil {
			fixtureDB.Close()
		}
		_, err := admin.Exec(context.Background(), "DROP DATABASE "+pgx.Identifier{database}.Sanitize()+" WITH (FORCE)")
		require.NoError(t, err)
	}()
	fixtureCfg := cfg.Copy()
	fixtureCfg.ConnConfig.Database = database
	fixtureDB, err = pgxpool.NewWithConfig(ctx, fixtureCfg)
	require.NoError(t, err)
	_, err = fixtureDB.Exec(ctx, `CREATE TABLE public.schema_migrations(name text primary key,checksum text not null,applied_at timestamptz not null default now())`)
	require.NoError(t, err)
	entries, err := migrations.FS.ReadDir(".")
	require.NoError(t, err)
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() > "005_assignment_suspend.sql" {
			continue
		}
		raw, err := migrations.FS.ReadFile(entry.Name())
		require.NoError(t, err)
		_, err = fixtureDB.Exec(ctx, string(raw))
		require.NoError(t, err)
		digest := sha256.Sum256(raw)
		_, err = fixtureDB.Exec(ctx, `INSERT INTO public.schema_migrations(name,checksum) VALUES($1,$2)`, entry.Name(), hex.EncodeToString(digest[:]))
		require.NoError(t, err)
	}
	f := seedFixture(t, ctx, fixtureDB, campaign.StateOpen, time.Now().Add(time.Hour))
	_, err = fixtureDB.Exec(ctx, `UPDATE assignments SET active=false,suspend_pending=true,outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	require.ErrorContains(t, postgres.Migrate(ctx, fixtureDB), "match model requires clean test state")
	require.ErrorContains(t, postgres.Migrate(ctx, fixtureDB), "match model requires clean test state", "restart must preserve refusal without mutating prior journal")
	repo := postgres.NewAssignmentRepository(fixtureDB)
	row, err := repo.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.EqualValues(t, 1, row.Assignment.IntentRevision)
	require.EqualValues(t, 1, row.Assignment.SuspendRevision)
	require.Equal(t, campaign.OutcomeReady, *row.Assignment.Outcome)
	records, err := repo.LoadActive(ctx)
	require.NoError(t, err)
	require.True(t, findRecord(t, records, f.AssignmentID).SuspendPending)
	op, err := repo.Ensure(ctx, f.AssignmentID, 0, reconcile.RuntimeIntentSuspend, "cf-fixture", 1)
	require.NoError(t, err)
	require.NoError(t, repo.Transition(ctx, op, reconcile.RuntimeStatusSubmitted, "run-original", ""))
	restarted := postgres.NewAssignmentRepository(fixtureDB)
	recovered, err := restarted.FindUnfinished(ctx, "cf-fixture")
	require.NoError(t, err)
	require.Equal(t, op.OperationKey, recovered.OperationKey)
	require.Equal(t, "run-original", recovered.ExternalRef)
	var unresolved int
	require.NoError(t, fixtureDB.QueryRow(ctx, `SELECT count(*) FROM assignment_runtime_operations WHERE status<>'succeeded'`).Scan(&unresolved))
	require.Equal(t, 1, unresolved, "downgrade preflight must refuse to discard this operation")
}

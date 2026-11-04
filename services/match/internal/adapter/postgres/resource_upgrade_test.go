package postgres_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strings"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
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
	// New readers deliberately require the new schema. Verify the refusal keeps
	// the old state readable by its own schema instead of running a mixed version.
	var generation int
	require.NoError(t, fixtureDB.QueryRow(ctx, `SELECT generation FROM assignments WHERE id=$1`, f.AssignmentID).Scan(&generation))
	require.Equal(t, 0, generation)
	var pending bool
	var intent, suspend int64
	require.NoError(t, fixtureDB.QueryRow(ctx, `SELECT suspend_pending,intent_revision,suspend_revision FROM assignments WHERE id=$1`, f.AssignmentID).Scan(&pending, &intent, &suspend))
	require.True(t, pending)
	require.EqualValues(t, 1, intent)
	require.EqualValues(t, 1, suspend)
	_, err = fixtureDB.Exec(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent_revision,intent,topology,operation_key,status,external_ref) VALUES($1,0,1,'suspend','old-suspend-topology','old-suspend-key','submitted','old-suspend-run')`, f.AssignmentID)
	require.NoError(t, err)
	require.ErrorContains(t, postgres.Migrate(ctx, fixtureDB), "match model requires clean test state")
	var key, ref, status string
	require.NoError(t, fixtureDB.QueryRow(ctx, `SELECT operation_key,external_ref,status FROM assignment_runtime_operations WHERE assignment_id=$1`, f.AssignmentID).Scan(&key, &ref, &status))
	require.Equal(t, "old-suspend-key", key)
	require.Equal(t, "old-suspend-run", ref)
	require.Equal(t, "submitted", status)
	var hasMatch bool
	require.NoError(t, fixtureDB.QueryRow(ctx, `SELECT to_regclass('matches') IS NOT NULL`).Scan(&hasMatch))
	require.False(t, hasMatch)
}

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
	"git.pku.edu.cn/oslab/sysfield/services/match/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

func TestReleaseMigrationRepairsOnlyUnambiguousLiveMembership(t *testing.T) {
	dsn := os.Getenv(testDatabaseURLEnv)
	if dsn == "" {
		t.Skip("disposable database required")
	}
	admin, err := pgxpool.New(t.Context(), dsn)
	require.NoError(t, err)
	defer admin.Close()
	for _, kind := range []string{"paused", "retired", "ambiguous"} {
		t.Run(kind, func(t *testing.T) {
			name := strings.ReplaceAll(randomID(t, "release_upgrade"), "-", "_")
			_, err := admin.Exec(t.Context(), "CREATE DATABASE "+pgx.Identifier{name}.Sanitize())
			require.NoError(t, err)
			cfg, err := pgxpool.ParseConfig(dsn)
			require.NoError(t, err)
			cfg.ConnConfig.Database = name
			db, err := pgxpool.NewWithConfig(t.Context(), cfg)
			require.NoError(t, err)
			defer func() {
				db.Close()
				_, e := admin.Exec(context.Background(), "DROP DATABASE "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
				require.NoError(t, e)
			}()
			_, err = db.Exec(t.Context(), `CREATE TABLE schema_migrations(name text PRIMARY KEY,checksum text NOT NULL,applied_at timestamptz NOT NULL DEFAULT now())`)
			require.NoError(t, err)
			entries, err := migrations.FS.ReadDir(".")
			require.NoError(t, err)
			for _, entry := range entries {
				if !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() >= "028_scenario_release.sql" {
					continue
				}
				raw, e := migrations.FS.ReadFile(entry.Name())
				require.NoError(t, e)
				_, e = db.Exec(t.Context(), string(raw))
				require.NoError(t, e)
				sum := sha256.Sum256(raw)
				_, e = db.Exec(t.Context(), `INSERT INTO schema_migrations(name,checksum) VALUES($1,$2)`, entry.Name(), hex.EncodeToString(sum[:]))
				require.NoError(t, e)
			}
			f := seedFixture(t, t.Context(), db, "open", time.Now().Add(time.Hour))
			_, err = db.Exec(t.Context(), `DELETE FROM match_current_environments WHERE assignment_id=$1`, f.AssignmentID)
			require.NoError(t, err)
			switch kind {
			case "paused":
				_, err = db.Exec(t.Context(), `UPDATE assignments SET admin_paused=true,active=false,suspend_pending=true WHERE id=$1`, f.AssignmentID)
			case "retired":
				_, err = db.Exec(t.Context(), `UPDATE assignments SET retired_at=now() WHERE id=$1`, f.AssignmentID)
			case "ambiguous":
				second := randomID(t, "duplicate")
				_, err = db.Exec(t.Context(), `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at) SELECT $2,campaign_id,team_id,revision_id,$2,inputs_digest,ready_deadline_at FROM assignments WHERE id=$1`, f.AssignmentID, second)
				require.NoError(t, err)
				_, err = db.Exec(t.Context(), `INSERT INTO match_environments(match_id,campaign_id,assignment_id,scenario_revision_id,ordinal) SELECT match_id,campaign_id,$2,scenario_revision_id,ordinal FROM match_environments WHERE assignment_id=$1`, f.AssignmentID, second)
			}
			require.NoError(t, err)
			err = postgres.Migrate(t.Context(), db)
			if kind == "ambiguous" {
				require.ErrorContains(t, err, "ambiguous current environments")
				var applied bool
				require.NoError(t, db.QueryRow(t.Context(), `SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE name='028_scenario_release.sql')`).Scan(&applied))
				require.False(t, applied)
				return
			}
			require.NoError(t, err)
			require.NoError(t, postgres.Migrate(t.Context(), db), "replaying migration must be harmless")
			var n int
			require.NoError(t, db.QueryRow(t.Context(), `SELECT count(*) FROM match_current_environments WHERE assignment_id=$1`, f.AssignmentID).Scan(&n))
			if kind == "paused" {
				require.Equal(t, 1, n)
			} else {
				require.Zero(t, n)
			}
			var mode string
			require.NoError(t, db.QueryRow(t.Context(), `SELECT release_mode FROM campaign_scenarios WHERE campaign_id=$1`, f.CampaignID).Scan(&mode))
			require.Equal(t, "auto", mode)
		})
	}
}

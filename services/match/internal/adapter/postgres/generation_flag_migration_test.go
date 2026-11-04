package postgres_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"os"
	"strings"
	"testing"
	"time"
)

func TestGenerationMigrationRejectsOldFlagAndApplyState(t *testing.T) {
	dsn := os.Getenv(testDatabaseURLEnv)
	if dsn == "" {
		t.Skip("disposable database required")
	}
	admin, err := pgxpool.New(t.Context(), dsn)
	require.NoError(t, err)
	defer admin.Close()
	for _, kind := range []string{"flag", "apply"} {
		t.Run(kind, func(t *testing.T) {
			name := strings.ReplaceAll(randomID(t, "flag_upgrade"), "-", "_")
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
				if !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() > "008_apply_runtime_operations.sql" {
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
			if kind == "flag" {
				_, err = db.Exec(t.Context(), `INSERT INTO canaries(assignment_id,key,digest) VALUES($1,'flag','old')`, f.AssignmentID)
			} else {
				_, err = db.Exec(t.Context(), `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent_revision,intent,topology,operation_key,apply_revision,input_digest,apply_deadline) VALUES($1,0,1,'apply','old-topology','old-key','rev','old-input',now()+interval '1 hour')`, f.AssignmentID)
			}
			require.NoError(t, err)
			require.ErrorContains(t, postgres.Migrate(t.Context(), db), "require clean test state")
			var intact bool
			require.NoError(t, db.QueryRow(t.Context(), `SELECT to_regclass('canaries') IS NOT NULL AND to_regclass('flag_instances') IS NULL AND NOT EXISTS(SELECT 1 FROM schema_migrations WHERE name='009_generation_flag_instances.sql')`).Scan(&intact))
			require.True(t, intact)
		})
	}
}

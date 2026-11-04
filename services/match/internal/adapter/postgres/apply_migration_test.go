package postgres_test

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestApplyMigrationPreservesExistingDestroyJournal(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	schema := pgx.Identifier{randomID(t, "upgrade")}.Sanitize()
	_, err = tx.Exec(ctx, `CREATE SCHEMA `+schema)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `SET LOCAL search_path TO `+schema+`, public`)
	require.NoError(t, err)
	original, err := migrations.FS.ReadFile("007_assignment_runtime_operations.sql")
	require.NoError(t, err)
	_, err = tx.Exec(ctx, string(original))
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent_revision,intent,topology,operation_key,status,external_ref) VALUES($1,0,1,'suspend','cf-old','suspend:old:0:1','running','old-run')`, f.AssignmentID)
	require.NoError(t, err)
	extension, err := migrations.FS.ReadFile("008_apply_runtime_operations.sql")
	require.NoError(t, err)
	_, err = tx.Exec(ctx, string(extension))
	require.NoError(t, err)
	var ref, status string
	require.NoError(t, tx.QueryRow(ctx, `SELECT external_ref,status FROM assignment_runtime_operations WHERE operation_key='suspend:old:0:1'`).Scan(&ref, &status))
	require.Equal(t, "old-run", ref)
	require.Equal(t, "running", status)
	_, err = tx.Exec(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent_revision,intent,topology,operation_key,apply_revision,input_digest,apply_deadline) VALUES($1,1,2,'apply','cf-new','apply:new:1:2','sha256:rev','digest',now())`, f.AssignmentID)
	require.NoError(t, err)
}

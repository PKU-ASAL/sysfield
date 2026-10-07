package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRuntimeDiagnosticsPreservesUnresolvedOwnership(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	repo := newReadFixture(pool).AssignmentRepository
	before, err := repo.RuntimeDiagnostics(ctx)
	require.NoError(t, err)
	counts := map[string]int64{}
	for _, r := range before {
		counts[r.Intent+":"+r.Status] = r.Operations
	}
	for i, status := range []string{"pending", "blocked", "apply_failed", "succeeded", "handed_off"} {
		_, err = pool.Exec(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent_revision,intent,topology,operation_key,status,apply_revision,input_digest,apply_deadline,created_at,next_attempt_at,last_error) VALUES($1,$2,1,'apply',$3,$3,$4,'revision','sensitive-digest',now()+interval '1 hour',now()-interval '10 minutes',now()+interval '1 hour','private provider error')`, f.AssignmentID, i, f.AssignmentID+status, status)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DELETE FROM assignment_runtime_operations WHERE assignment_id=$1`, f.AssignmentID)
	})
	records, err := repo.RuntimeDiagnostics(ctx)
	require.NoError(t, err)
	observed := map[string]bool{}
	for _, record := range records {
		require.NotContains(t, []string{"succeeded", "handed_off"}, record.Status)
		if record.Intent != "apply" {
			continue
		}
		if record.Status == "pending" || record.Status == "blocked" || record.Status == "apply_failed" {
			observed[record.Status] = true
			require.Equal(t, counts["apply:"+record.Status]+1, record.Operations)
			require.GreaterOrEqual(t, record.OldestAgeSeconds, float64(600))
			require.GreaterOrEqual(t, record.ErrorOperations, int64(1))
			if record.Status == "pending" {
				require.GreaterOrEqual(t, record.BackoffOperations, int64(1))
			} else {
				require.Zero(t, record.BackoffOperations)
			}
		}
	}
	require.Len(t, observed, 3)
}

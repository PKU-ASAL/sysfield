package postgres

import (
	"context"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
)

// RuntimeDiagnostics reads only unresolved ownership, matching the unfinished
// topology partial index. Completed history cannot make this aggregation grow.
// Failed/blocked Apply remains unresolved until an explicit business handoff.
func (r *AssignmentRepository) RuntimeDiagnostics(ctx context.Context) ([]reconcile.RuntimeDiagnostic, error) {
	rows, err := r.pool.Query(ctx, `SELECT intent,status,count(*),
 GREATEST(0,EXTRACT(EPOCH FROM statement_timestamp()-min(created_at)))::double precision,
 count(*) FILTER(WHERE last_error IS NOT NULL AND last_error<>''),
 count(*) FILTER(WHERE last_error IS NOT NULL AND last_error<>'' AND next_attempt_at>statement_timestamp() AND status IN ('pending','submitted','running','destroyed','deleting','resupply'))
 FROM assignment_runtime_operations
 WHERE status NOT IN ('succeeded','handed_off')
 GROUP BY intent,status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []reconcile.RuntimeDiagnostic
	for rows.Next() {
		var item reconcile.RuntimeDiagnostic
		if err = rows.Scan(&item.Intent, &item.Status, &item.Operations, &item.OldestAgeSeconds, &item.ErrorOperations, &item.BackoffOperations); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

var _ reconcile.RuntimeDiagnosticsReader = (*AssignmentRepository)(nil)

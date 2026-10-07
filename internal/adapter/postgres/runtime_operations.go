package postgres

import (
	"context"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/app/reconcile"
)

const runtimeOperationColumns = `id,assignment_id,generation,intent,topology,operation_key,COALESCE(external_ref,''),status,COALESCE(last_error,''),intent_revision,version`

func scanRuntimeOperation(row rowScanner) (reconcile.RuntimeOperation, error) {
	var op reconcile.RuntimeOperation
	err := row.Scan(&op.ID, &op.AssignmentID, &op.Generation, &op.Intent, &op.Topology, &op.OperationKey, &op.ExternalRef, &op.Status, &op.LastError, &op.IntentRevision, &op.Version)
	return op, err
}

// Ensure never modifies an existing intent's immutable topology or identity.
func (r *AssignmentRepository) Ensure(ctx context.Context, assignment string, generation int, intent reconcile.RuntimeOperationIntent, topology string, revision int64) (reconcile.RuntimeOperation, error) {
	if topology == "" || revision < 1 {
		return reconcile.RuntimeOperation{}, fmt.Errorf("invalid runtime intent")
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return reconcile.RuntimeOperation{}, err
	}
	defer tx.Rollback(ctx)
	key := reconcile.RuntimeOperationKey(assignment, generation, intent, revision)
	_, err = tx.Exec(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent,topology,operation_key,intent_revision) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (assignment_id,generation,intent,intent_revision) DO NOTHING`, assignment, generation, intent, topology, key, revision)
	if err != nil {
		return reconcile.RuntimeOperation{}, err
	}
	op, err := scanRuntimeOperation(tx.QueryRow(ctx, `SELECT `+runtimeOperationColumns+` FROM assignment_runtime_operations WHERE operation_key=$1`, key))
	if err != nil {
		return op, err
	}
	if op.Topology != topology {
		return op, reconcile.ErrRuntimeOperationConflict
	}
	return op, tx.Commit(ctx)
}
func (r *AssignmentRepository) Load(ctx context.Context, id string) (reconcile.RuntimeOperation, error) {
	return scanRuntimeOperation(r.pool.QueryRow(ctx, `SELECT `+runtimeOperationColumns+` FROM assignment_runtime_operations WHERE id=$1`, id))
}
func (r *AssignmentRepository) Transition(ctx context.Context, expected reconcile.RuntimeOperation, status reconcile.RuntimeOperationStatus, ref, message string) error {
	if !reconcile.ValidRuntimeTransition(expected.Status, status) {
		return fmt.Errorf("invalid runtime operation transition %s to %s", expected.Status, status)
	}
	if ref == "" || (expected.ExternalRef != "" && ref != expected.ExternalRef) {
		return reconcile.ErrRuntimeOperationConflict
	}
	tag, err := r.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status=$4,external_ref=$5,last_error=NULLIF($6,''),version=version+1,attempts=attempts+1,updated_at=now() WHERE id=$1 AND version=$2 AND status=$3 AND operation_key=$7 AND topology=$8 AND COALESCE(external_ref,'')=$9`, expected.ID, expected.Version, expected.Status, status, ref, message, expected.OperationKey, expected.Topology, expected.ExternalRef)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return reconcile.ErrRuntimeOperationConflict
	}
	return nil
}

var _ reconcile.RuntimeOperationStore = (*AssignmentRepository)(nil)

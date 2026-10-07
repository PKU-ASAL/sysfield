package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/app/reconcile"
)

func (r *AssignmentRepository) EnsureRuntimeOperation(ctx context.Context, assignmentID string, generation int, intent reconcile.RuntimeOperationIntent, topology string) (reconcile.RuntimeOperation, error) {
	key := reconcile.RuntimeOperationKey(assignmentID, generation, intent)
	var op reconcile.RuntimeOperation
	err := r.pool.QueryRow(ctx, `
		INSERT INTO assignment_runtime_operations (assignment_id,generation,intent,topology,operation_key)
		VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT (assignment_id,generation,intent) DO UPDATE SET topology=EXCLUDED.topology, updated_at=now()
		RETURNING id,assignment_id,generation,intent,topology,operation_key,COALESCE(external_ref,''),status,COALESCE(last_error,'')`, assignmentID, generation, string(intent), topology, key).Scan(
		&op.ID, &op.AssignmentID, &op.Generation, &op.Intent, &op.Topology, &op.OperationKey, &op.ExternalRef, &op.Status, &op.LastError)
	if err != nil {
		return reconcile.RuntimeOperation{}, fmt.Errorf("postgres: ensure runtime operation: %w", err)
	}
	return op, nil
}

func (r *AssignmentRepository) LoadRuntimeOperation(ctx context.Context, id string) (reconcile.RuntimeOperation, error) {
	return r.loadRuntimeOperation(ctx, `WHERE id=$1`, id)
}

func (r *AssignmentRepository) loadRuntimeOperation(ctx context.Context, clause string, args ...any) (reconcile.RuntimeOperation, error) {
	var op reconcile.RuntimeOperation
	err := r.pool.QueryRow(ctx, `SELECT id,assignment_id,generation,intent,topology,operation_key,COALESCE(external_ref,''),status,COALESCE(last_error,'') FROM assignment_runtime_operations `+clause, args...).Scan(
		&op.ID, &op.AssignmentID, &op.Generation, &op.Intent, &op.Topology, &op.OperationKey, &op.ExternalRef, &op.Status, &op.LastError)
	if err != nil {
		return reconcile.RuntimeOperation{}, fmt.Errorf("postgres: load runtime operation: %w", err)
	}
	return op, nil
}

func (r *AssignmentRepository) MarkRuntimeOperationSubmitted(ctx context.Context, id, externalRef string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET external_ref=$2,status='submitted',attempts=attempts+1,last_error=NULL,updated_at=now() WHERE id=$1`, id, externalRef)
	if err != nil {
		return fmt.Errorf("postgres: mark runtime operation submitted: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (r *AssignmentRepository) MarkRuntimeOperationObserved(ctx context.Context, id string, status reconcile.RuntimeOperationStatus, message string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status=$2,last_error=NULLIF($3,''),updated_at=now() WHERE id=$1`, id, string(status), message)
	if err != nil {
		return fmt.Errorf("postgres: mark runtime operation observed: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func (r *AssignmentRepository) RetryRuntimeOperation(ctx context.Context, id, message string) error {
	tag, err := r.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status='pending',attempts=attempts+1,last_error=$2,next_attempt_at=now(),updated_at=now() WHERE id=$1`, id, message)
	if err != nil {
		return fmt.Errorf("postgres: retry runtime operation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

var _ interface {
	EnsureRuntimeOperation(context.Context, string, int, reconcile.RuntimeOperationIntent, string) (reconcile.RuntimeOperation, error)
	LoadRuntimeOperation(context.Context, string) (reconcile.RuntimeOperation, error)
	MarkRuntimeOperationSubmitted(context.Context, string, string) error
	MarkRuntimeOperationObserved(context.Context, string, reconcile.RuntimeOperationStatus, string) error
	RetryRuntimeOperation(context.Context, string, string) error
} = (*AssignmentRepository)(nil)

// RuntimeOperationStore adapters keep the application port independent from
// PostgreSQL naming while the repository continues to host assignment data.
func (r *AssignmentRepository) Ensure(ctx context.Context, a string, g int, i reconcile.RuntimeOperationIntent, t string) (reconcile.RuntimeOperation, error) {
	return r.EnsureRuntimeOperation(ctx, a, g, i, t)
}
func (r *AssignmentRepository) Load(ctx context.Context, id string) (reconcile.RuntimeOperation, error) {
	return r.LoadRuntimeOperation(ctx, id)
}
func (r *AssignmentRepository) Submitted(ctx context.Context, id, ref string) error {
	return r.MarkRuntimeOperationSubmitted(ctx, id, ref)
}
func (r *AssignmentRepository) Observed(ctx context.Context, id string, status reconcile.RuntimeOperationStatus, message string) error {
	return r.MarkRuntimeOperationObserved(ctx, id, status, message)
}
func (r *AssignmentRepository) Retry(ctx context.Context, id, message string) error {
	return r.RetryRuntimeOperation(ctx, id, message)
}

var _ reconcile.RuntimeOperationStore = (*AssignmentRepository)(nil)

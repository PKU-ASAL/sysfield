package postgres

import (
	"context"
	"errors"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"time"
)

const runtimeOperationColumns = `id,assignment_id,generation,intent,topology,operation_key,COALESCE(external_ref,''),status,COALESCE(last_error,''),intent_revision,version,attempts,next_attempt_at,COALESCE(apply_revision,''),COALESCE(input_digest,''),apply_deadline`

func scanRuntimeOperation(row rowScanner) (reconcile.RuntimeOperation, error) {
	var op reconcile.RuntimeOperation
	var deadline *time.Time
	err := row.Scan(&op.ID, &op.AssignmentID, &op.Generation, &op.Intent, &op.Topology, &op.OperationKey, &op.ExternalRef, &op.Status, &op.LastError, &op.IntentRevision, &op.Version, &op.Attempts, &op.NextAttemptAt, &op.Revision, &op.InputDigest, &deadline)
	if deadline != nil {
		op.Deadline = *deadline
	}
	return op, err
}

// Ensure never modifies an existing intent's immutable topology or identity.
func (r *AssignmentRepository) Ensure(ctx context.Context, assignment string, generation int, intent reconcile.RuntimeOperationIntent, topology string, revision int64) (reconcile.RuntimeOperation, error) {
	if topology == "" || revision < 1 || intent == reconcile.RuntimeIntentApply {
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
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return reconcile.RuntimeOperation{}, reconcile.ErrRuntimeOperationConflict
		}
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
	valid := reconcile.ValidRuntimeTransition(expected.Status, status)
	if expected.Intent == reconcile.RuntimeIntentApply {
		valid = reconcile.ValidApplyTransition(expected.Status, status)
	}
	if !valid {
		return fmt.Errorf("invalid runtime operation transition %s to %s", expected.Status, status)
	}
	if (ref == "" && status != reconcile.RuntimeStatusBlocked) || (expected.ExternalRef != "" && ref != expected.ExternalRef) {
		return reconcile.ErrRuntimeOperationConflict
	}
	tag, err := r.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status=$4,external_ref=NULLIF($5,''),last_error=NULLIF($6,''),version=version+1,attempts=attempts+1,next_attempt_at=now(),updated_at=now() WHERE id=$1 AND version=$2 AND status=$3 AND operation_key=$7 AND topology=$8 AND COALESCE(external_ref,'')=$9 AND intent=$10`, expected.ID, expected.Version, expected.Status, status, ref, message, expected.OperationKey, expected.Topology, expected.ExternalRef, expected.Intent)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return reconcile.ErrRuntimeOperationConflict
	}
	return nil
}

var _ reconcile.RuntimeOperationStore = (*AssignmentRepository)(nil)

// Failed operations still own their topology until explicitly recovered.
func (r *AssignmentRepository) FindUnfinished(ctx context.Context, topology string) (*reconcile.RuntimeOperation, error) {
	op, err := scanRuntimeOperation(r.pool.QueryRow(ctx, `SELECT `+runtimeOperationColumns+` FROM assignment_runtime_operations WHERE topology=$1 AND status NOT IN ('succeeded','handed_off')`, topology))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &op, nil
}

// FindLatest returns the newest operation for a topology regardless of its
// status. Terminal cleanup uses it to distinguish a provider-confirmed release
// from a generation that never had a runtime intent at all.
func (r *AssignmentRepository) FindLatest(ctx context.Context, topology string) (*reconcile.RuntimeOperation, error) {
	op, err := scanRuntimeOperation(r.pool.QueryRow(ctx, `SELECT `+runtimeOperationColumns+` FROM assignment_runtime_operations WHERE topology=$1 ORDER BY updated_at DESC, id DESC LIMIT 1`, topology))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &op, nil
}

// ResolveAbsentRelease closes a failed release intent that never admitted a
// provider run. The caller has already verified, through the topology
// observer, that the topology is authoritatively absent. Failed operations
// with an external reference may have produced effects and are never resolved
// here; they still require an operator.
func (r *AssignmentRepository) ResolveAbsentRelease(ctx context.Context, op reconcile.RuntimeOperation) error {
	tag, err := r.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status='succeeded',external_ref=NULL,last_error=NULL,version=version+1,attempts=attempts+1,next_attempt_at=now(),updated_at=now() WHERE id=$1 AND version=$2 AND status IN ('pending','failed') AND COALESCE(external_ref,'')='' AND intent IN ('archive','suspend','destroy')`, op.ID, op.Version)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return reconcile.ErrRuntimeOperationConflict
	}
	return nil
}

func (r *AssignmentRepository) RecordRetry(ctx context.Context, op reconcile.RuntimeOperation, code string) error {
	switch code {
	case "provider_pending", "request_interrupted", "step_pending_unconfirmed", "step_submitted_unconfirmed", "step_running_unconfirmed", "step_destroyed_unconfirmed", "step_deleting_unconfirmed":
	default:
		return fmt.Errorf("invalid retry code")
	}
	tag, err := r.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET last_error=$4,version=version+1,attempts=attempts+1,next_attempt_at=now()+LEAST(60, power(2,LEAST(attempts,6))) * interval '1 second',updated_at=now() WHERE id=$1 AND version=$2 AND status=$3 AND status NOT IN ('succeeded','failed','apply_failed','handed_off','blocked')`, op.ID, op.Version, op.Status, code)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return reconcile.ErrRuntimeOperationConflict
	}
	return nil
}

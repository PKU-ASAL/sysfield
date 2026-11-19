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

const runtimeOperationColumns = `id,assignment_id,generation,intent,topology,operation_key,COALESCE(external_ref,''),status,COALESCE(last_error,''),COALESCE(error_class,''),intent_revision,version,attempts,next_attempt_at,COALESCE(apply_revision,''),COALESCE(input_digest,''),apply_deadline,retry`

func scanRuntimeOperation(row rowScanner) (reconcile.RuntimeOperation, error) {
	var op reconcile.RuntimeOperation
	var deadline *time.Time
	err := row.Scan(&op.ID, &op.AssignmentID, &op.Generation, &op.Intent, &op.Topology, &op.OperationKey, &op.ExternalRef, &op.Status, &op.LastError, &op.ErrorClass, &op.IntentRevision, &op.Version, &op.Attempts, &op.NextAttemptAt, &op.Revision, &op.InputDigest, &deadline, &op.Retry)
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
	_, err = tx.Exec(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent,topology,operation_key,intent_revision) VALUES($1,$2,$3,$4,$5,$6) ON CONFLICT (assignment_id,generation,intent,intent_revision,retry) DO NOTHING`, assignment, generation, intent, topology, key, revision)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return reconcile.RuntimeOperation{}, reconcile.ErrRuntimeOperationConflict
		}
		return reconcile.RuntimeOperation{}, err
	}
	// A failed attempt may have been handed to a later one: the intent is
	// represented by its newest attempt.
	op, err := scanRuntimeOperation(tx.QueryRow(ctx, `SELECT `+runtimeOperationColumns+` FROM assignment_runtime_operations WHERE assignment_id=$1 AND generation=$2 AND intent=$3 AND intent_revision=$4 ORDER BY retry DESC LIMIT 1`, assignment, generation, intent, revision))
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
func (r *AssignmentRepository) Transition(ctx context.Context, expected reconcile.RuntimeOperation, status reconcile.RuntimeOperationStatus, ref, message, errorClass string) error {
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
	tag, err := r.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status=$4,external_ref=NULLIF($5,''),last_error=NULLIF($6,''),error_class=$11,version=version+1,attempts=attempts+1,next_attempt_at=now(),updated_at=now() WHERE id=$1 AND version=$2 AND status=$3 AND operation_key=$7 AND topology=$8 AND COALESCE(external_ref,'')=$9 AND intent=$10`, expected.ID, expected.Version, expected.Status, status, ref, message, expected.OperationKey, expected.Topology, expected.ExternalRef, expected.Intent, errorClass)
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

// FindLatest orders by business intent, then creation within a revision.
// Updating an older operation cannot make it supersede a newer intent.
func (r *AssignmentRepository) FindLatest(ctx context.Context, topology string) (*reconcile.RuntimeOperation, error) {
	op, err := scanRuntimeOperation(r.pool.QueryRow(ctx, `SELECT `+runtimeOperationColumns+` FROM assignment_runtime_operations WHERE topology=$1 ORDER BY intent_revision DESC, created_at DESC, id DESC LIMIT 1`, topology))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &op, nil
}

// RetryFailedRelease replaces a failed release attempt with the next one in a
// single transaction. The failed row keeps its run reference and error and
// gives up the topology; the new row takes it under a new operation key. Only
// a row that is still failed at the caller's version qualifies, so a run that
// may still be working is never duplicated and two callers cannot fork.
func (r *AssignmentRepository) RetryFailedRelease(ctx context.Context, failed reconcile.RuntimeOperation) (reconcile.RuntimeOperation, error) {
	switch failed.Intent {
	case reconcile.RuntimeIntentArchive, reconcile.RuntimeIntentSuspend, reconcile.RuntimeIntentDestroy, reconcile.RuntimeIntentRebuild:
	default:
		return reconcile.RuntimeOperation{}, reconcile.ErrRuntimeOperationConflict
	}
	if failed.Status != reconcile.RuntimeStatusFailed {
		return reconcile.RuntimeOperation{}, reconcile.ErrRuntimeOperationConflict
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return reconcile.RuntimeOperation{}, err
	}
	defer tx.Rollback(ctx)
	if err = lockAssignmentLifecycle(ctx, tx, failed.AssignmentID); err != nil {
		return reconcile.RuntimeOperation{}, err
	}
	tag, err := tx.Exec(ctx, `UPDATE assignment_runtime_operations SET status='handed_off',version=version+1,updated_at=now() WHERE id=$1 AND version=$2 AND status='failed' AND intent=$3 AND operation_key=$4 AND topology=$5 AND retry=$6`, failed.ID, failed.Version, failed.Intent, failed.OperationKey, failed.Topology, failed.Retry)
	if err != nil {
		return reconcile.RuntimeOperation{}, err
	}
	if tag.RowsAffected() != 1 {
		return reconcile.RuntimeOperation{}, reconcile.ErrRuntimeOperationConflict
	}
	retry := failed.Retry + 1
	key := reconcile.ReleaseAttemptKey(failed.AssignmentID, failed.Generation, failed.Intent, failed.IntentRevision, retry)
	op, err := scanRuntimeOperation(tx.QueryRow(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent,topology,operation_key,intent_revision,retry) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING `+runtimeOperationColumns, failed.AssignmentID, failed.Generation, failed.Intent, failed.Topology, key, failed.IntentRevision, retry))
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return reconcile.RuntimeOperation{}, reconcile.ErrRuntimeOperationConflict
		}
		return op, err
	}
	return op, tx.Commit(ctx)
}

// ResolveAbsentRelease settles a pending/failed release without a recorded run
// reference. Empty reference is not proof of non-admission: the caller must
// verify explicit catalog absence first. Recorded failed runs require recovery.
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
	case "provider_pending", "request_interrupted", "placement_unavailable", "worker_admission_refused", "step_pending_unconfirmed", "step_submitted_unconfirmed", "step_running_unconfirmed", "step_destroyed_unconfirmed", "step_deleting_unconfirmed":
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

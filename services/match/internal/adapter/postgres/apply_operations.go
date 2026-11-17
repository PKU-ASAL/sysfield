package postgres

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"time"
)

func (r *AssignmentRepository) EnsureApply(ctx context.Context, a string, g int, topology string, intentRevision int64, revision, digest string, deadline time.Time) (reconcile.RuntimeOperation, error) {
	if topology == "" || intentRevision < 1 || revision == "" || len(digest) != 64 || deadline.IsZero() {
		return reconcile.RuntimeOperation{}, reconcile.ErrRuntimeOperationConflict
	}
	// PostgreSQL timestamps have microsecond precision. Canonicalize before the
	// first request so a restart cannot alter the provider payload fingerprint.
	deadline = deadline.UTC().Truncate(time.Microsecond)
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return reconcile.RuntimeOperation{}, err
	}
	defer tx.Rollback(ctx)
	if err = lockAssignmentLifecycle(ctx, tx, a); err != nil {
		return reconcile.RuntimeOperation{}, err
	}
	if err = requireRelease(ctx, tx, a); err != nil {
		return reconcile.RuntimeOperation{}, err
	}
	key := reconcile.RuntimeOperationKey(a, g, reconcile.RuntimeIntentApply, intentRevision)
	_, err = tx.Exec(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent,topology,operation_key,intent_revision,apply_revision,input_digest,apply_deadline) VALUES($1,$2,'apply',$3,$4,$5,$6,$7,$8) ON CONFLICT(assignment_id,generation,intent,intent_revision,retry) DO NOTHING`, a, g, topology, key, intentRevision, revision, digest, deadline)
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
	if op.Topology != topology || op.Revision != revision || op.InputDigest != digest || !op.Deadline.Equal(deadline) {
		return op, reconcile.ErrRuntimeOperationConflict
	}
	return op, tx.Commit(ctx)
}

func (r *AssignmentRepository) FindByOperationKey(ctx context.Context, key string) (*reconcile.RuntimeOperation, error) {
	op, err := scanRuntimeOperation(r.pool.QueryRow(ctx, `SELECT `+runtimeOperationColumns+` FROM assignment_runtime_operations WHERE operation_key=$1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &op, nil
}

var _ reconcile.ApplyOperationStore = (*AssignmentRepository)(nil)

// HandoffFailedApply preserves a verified failure while atomically transferring
// topology ownership to cleanup for a newer business intent. It never invents
// a success, retries a failed apply, or releases ownership on a network error.
// An apply the worker refused as a conflicting payload is such a failure too:
// it will never run, with or without a run reference.
func (r *AssignmentRepository) HandoffFailedApply(ctx context.Context, old reconcile.RuntimeOperation, intent reconcile.RuntimeOperationIntent, revision int64) (reconcile.RuntimeOperation, error) {
	if old.Intent != reconcile.RuntimeIntentApply || (old.Status != reconcile.RuntimeStatusApplyFailed && old.Status != reconcile.RuntimeStatusBlocked) || (intent != reconcile.RuntimeIntentArchive && intent != reconcile.RuntimeIntentSuspend && intent != reconcile.RuntimeIntentDestroy && intent != reconcile.RuntimeIntentRebuild) {
		return reconcile.RuntimeOperation{}, reconcile.ErrRuntimeOperationConflict
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return reconcile.RuntimeOperation{}, err
	}
	defer tx.Rollback(ctx)
	if err = lockAssignmentLifecycle(ctx, tx, old.AssignmentID); err != nil {
		return reconcile.RuntimeOperation{}, err
	}
	var current int64
	var state string
	var generation int
	var suspendRevision int64
	var suspendPending bool
	if err = tx.QueryRow(ctx, `SELECT a.intent_revision,CASE WHEN a.retired_at IS NOT NULL THEN 'archived' ELSE c.state END,a.generation,a.suspend_revision,a.suspend_pending FROM assignments a JOIN campaigns c ON c.id=a.campaign_id WHERE a.id=$1`, old.AssignmentID).Scan(&current, &state, &generation, &suspendRevision, &suspendPending); err != nil {
		return reconcile.RuntimeOperation{}, err
	}
	expectedRevision := current
	if intent == reconcile.RuntimeIntentSuspend {
		if !suspendPending || generation != old.Generation {
			return reconcile.RuntimeOperation{}, reconcile.ErrRuntimeOperationConflict
		}
		expectedRevision = suspendRevision
	}
	if (intent == reconcile.RuntimeIntentRebuild && generation <= old.Generation) || revision != expectedRevision || revision <= old.IntentRevision || (intent == reconcile.RuntimeIntentArchive && state != "archived") {
		return reconcile.RuntimeOperation{}, reconcile.ErrRuntimeOperationConflict
	}
	tag, err := tx.Exec(ctx, `UPDATE assignment_runtime_operations SET status='handed_off',version=version+1,updated_at=now() WHERE id=$1 AND version=$2 AND intent='apply' AND status=$9 AND COALESCE(external_ref,'')=$3 AND operation_key=$4 AND assignment_id=$5 AND topology=$6 AND generation=$7 AND intent_revision=$8`, old.ID, old.Version, old.ExternalRef, old.OperationKey, old.AssignmentID, old.Topology, old.Generation, old.IntentRevision, old.Status)
	if err != nil {
		return reconcile.RuntimeOperation{}, err
	}
	if tag.RowsAffected() != 1 {
		return reconcile.RuntimeOperation{}, reconcile.ErrRuntimeOperationConflict
	}
	key := reconcile.RuntimeOperationKey(old.AssignmentID, old.Generation, intent, revision)
	op, err := scanRuntimeOperation(tx.QueryRow(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent,topology,operation_key,intent_revision) VALUES($1,$2,$3,$4,$5,$6) RETURNING `+runtimeOperationColumns, old.AssignmentID, old.Generation, intent, old.Topology, key, revision))
	if err != nil {
		return op, err
	}
	return op, tx.Commit(ctx)
}

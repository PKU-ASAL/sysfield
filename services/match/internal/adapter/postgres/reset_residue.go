package postgres

import (
	"context"
	"errors"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5"
)

// releaseProof is true when the generation's runtime journal holds a release that succeeded. Succeeded means the
// matching run completed and the worker's own inventory was authoritatively empty (or the catalog showed the
// topology absent); nothing else counts, in particular not an administrator's say-so.
const releaseProof = `EXISTS(SELECT 1 FROM assignment_runtime_operations o WHERE o.assignment_id=g.assignment_id AND o.generation=g.generation AND o.intent IN ('suspend','destroy','archive') AND o.status='succeeded')`

// ResidueTarget names the worker that holds the generation's topology, for the caller to probe before it
// acknowledges anything. It applies the same conditions as AcknowledgeResidue except the observation of the worker.
func (s *AssignmentRepository) ResidueTarget(ctx context.Context, assignmentID string, generation int, p identity.Principal) (string, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	worker, _, err := residueChecks(ctx, tx, assignmentID, generation, p)
	return worker, err
}

// ReleaseStuck reads the generation's own release history and asks reconcile.ReleaseNeedsOperator whether retrying
// can still help. It only reads; the decision is the one the administrator's runtime view is built on.
func (s *AssignmentRepository) ReleaseStuck(ctx context.Context, assignmentID string, generation int) (string, bool, error) {
	// Oldest first, the order the decision reads them in. It is the reverse of FindLatest's, so the administrator's
	// runtime view and this agree on which attempt is the newest.
	rows, err := s.pool.Query(ctx, `SELECT `+runtimeOperationColumns+` FROM assignment_runtime_operations
 WHERE assignment_id=$1 AND generation=$2 ORDER BY intent_revision, created_at, id`, assignmentID, generation)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	var ops []reconcile.RuntimeOperation
	for rows.Next() {
		op, err := scanRuntimeOperation(rows)
		if err != nil {
			return "", false, err
		}
		ops = append(ops, op)
	}
	if err := rows.Err(); err != nil {
		return "", false, err
	}
	summary, stuck := reconcile.ReleaseNeedsOperator(ops)
	return summary, stuck, nil
}

// AcknowledgeResidue records that an administrator knows generation g of the assignment may still exist on a worker
// that cannot be reached, so the waiting reset may continue. It changes only what a reset waits for. It does not mark
// anything released, clear the quarantine, free the subnet or deregister a peer, and it is refused unless a reset is
// actually waiting on that generation, the generation is on the worker named, and no release has been proved.
func (s *AssignmentRepository) AcknowledgeResidue(ctx context.Context, assignmentID string, generation int, p identity.Principal, reason string, evidence reset.ResidueEvidence) error {
	reason = strings.TrimSpace(reason)
	if reason == "" {
		return reset.ErrReasonRequired
	}
	if len(reason) > 2000 {
		return reset.ErrReasonTooLong
	}
	if evidence.Worker == "" || strings.TrimSpace(evidence.Probe) == "" {
		return reset.ErrInvalidRequest
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	worker, acknowledged, err := residueChecks(ctx, tx, assignmentID, generation, p)
	if err != nil {
		return err
	}
	if acknowledged {
		return tx.Commit(ctx)
	}
	if worker != evidence.Worker {
		return reset.ErrResidueWrongWorker
	}
	if _, err = tx.Exec(ctx, `UPDATE assignment_generations SET residue_acknowledged_by=$3,residue_acknowledged_at=clock_timestamp(),residue_reason=$4,residue_worker=$5,residue_probe=$6
 WHERE assignment_id=$1 AND generation=$2`, assignmentID, generation, p.SubjectID, reason, evidence.Worker, strings.TrimSpace(evidence.Probe)); err != nil {
		return err
	}
	if err = resetEvent(ctx, tx, assignmentID, "residue_acknowledged", evidence.Worker); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// residueChecks enforces everything about the assignment, the generation and the worker that the database can know.
func residueChecks(ctx context.Context, tx pgx.Tx, assignmentID string, generation int, p identity.Principal) (worker string, acknowledged bool, err error) {
	if err = lockAssignmentLifecycle(ctx, tx, assignmentID); err != nil {
		return "", false, err
	}
	admin, _, _, err := resetActor(ctx, tx, assignmentID, p)
	if err != nil {
		return "", false, err
	}
	if !admin {
		return "", false, identity.ErrForbidden
	}
	var waiting bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM reset_requests WHERE assignment_id=$1 AND status='running' AND old_generation=$2)`, assignmentID, generation).Scan(&waiting); err != nil {
		return "", false, err
	}
	if !waiting {
		return "", false, reset.ErrResidueNoWaitingReset
	}
	var proved bool
	var topology string
	var at *string
	err = tx.QueryRow(ctx, `SELECT g.topology, `+releaseProof+`, g.residue_acknowledged_at::text FROM assignment_generations g WHERE g.assignment_id=$1 AND g.generation=$2`, assignmentID, generation).Scan(&topology, &proved, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, reset.ErrNotFound
	}
	if err != nil {
		return "", false, err
	}
	if err = tx.QueryRow(ctx, `SELECT worker FROM runtime_placements WHERE topology=$1`, topology).Scan(&worker); errors.Is(err, pgx.ErrNoRows) {
		return "", false, reset.ErrResidueNotNeeded // never placed: nothing can be stranded on a worker
	} else if err != nil {
		return "", false, err
	}
	if at != nil {
		return worker, true, nil
	}
	if proved {
		return "", false, reset.ErrResidueNotNeeded
	}
	return worker, false, nil
}

// ResidueGenerations lists the generations of the assignment whose residue has been acknowledged and not yet
// resolved: the reconcile loop keeps trying to release them without letting them block the current generation.
func (s *AssignmentRepository) ResidueGenerations(ctx context.Context, assignmentID string) (map[int]bool, error) {
	rows, err := s.pool.Query(ctx, `SELECT generation FROM assignment_generations WHERE assignment_id=$1 AND residue_acknowledged_at IS NOT NULL AND residue_resolved_at IS NULL`, assignmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]bool{}
	for rows.Next() {
		var g int
		if err := rows.Scan(&g); err != nil {
			return nil, err
		}
		out[g] = true
	}
	return out, rows.Err()
}

// ResolveResidues marks acknowledged residue resolved once the generation's own journal proves its release. It
// never resolves anything on a timer and returns how many it resolved.
func (s *AssignmentRepository) ResolveResidues(ctx context.Context) (int, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx)
	rows, err := tx.Query(ctx, `UPDATE assignment_generations g SET residue_resolved_at=clock_timestamp()
 WHERE g.residue_acknowledged_at IS NOT NULL AND g.residue_resolved_at IS NULL AND `+releaseProof+` RETURNING g.assignment_id,g.residue_worker`)
	if err != nil {
		return 0, err
	}
	type resolved struct{ assignment, worker string }
	var done []resolved
	for rows.Next() {
		var r resolved
		if err := rows.Scan(&r.assignment, &r.worker); err != nil {
			rows.Close()
			return 0, err
		}
		done = append(done, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, r := range done {
		if err := resetEvent(ctx, tx, r.assignment, "residue_resolved", r.worker); err != nil {
			return 0, err
		}
	}
	return len(done), tx.Commit(ctx)
}

// ResidueRecords returns every acknowledged residue of the assignment by generation, resolved or not.
func (s *AssignmentRepository) ResidueRecords(ctx context.Context, assignmentID string) (map[int]reset.ResidueRecord, error) {
	rows, err := s.pool.Query(ctx, `SELECT generation,residue_acknowledged_by,residue_acknowledged_at,COALESCE(residue_reason,''),residue_worker,COALESCE(residue_probe,''),residue_resolved_at
 FROM assignment_generations WHERE assignment_id=$1 AND residue_acknowledged_at IS NOT NULL`, assignmentID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int]reset.ResidueRecord{}
	for rows.Next() {
		var g int
		var r reset.ResidueRecord
		if err := rows.Scan(&g, &r.AcknowledgedBy, &r.AcknowledgedAt, &r.Reason, &r.Worker, &r.Observation, &r.ResolvedAt); err != nil {
			return nil, err
		}
		out[g] = r
	}
	return out, rows.Err()
}

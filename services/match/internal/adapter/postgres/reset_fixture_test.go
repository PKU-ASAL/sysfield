package postgres

// Test-only generation CAS fixture retained for low-level subnet/event regressions.
// Runtime reset uses AdvanceRequest exclusively; this method is not shipped.
import (
	"context"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"time"
)

// CommitReset advances a manually reset assignment while clearing its prior
// terminal projection. It intentionally keeps every older subnet allocation
// because those topologies remain available to operators for forensics until
// archive. The supplied fresh deadline never shortens an already-later one and
// never extends past the campaign window. An archived or already-destroyed
// assignment cannot be revived.
func (s *AssignmentRepository) CommitReset(ctx context.Context, assignmentID string, expectedVersion int64, nextGeneration int, readyDeadlineAt time.Time) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, fmt.Errorf("postgres: begin reset: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // rollback after commit is a documented no-op

	if err := lockSubnetAllocations(ctx, tx); err != nil {
		return false, err
	}
	if err := lockAssignmentLifecycle(ctx, tx, assignmentID); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE assignments AS a
		SET generation = $3, intent_revision = a.intent_revision + 1, outcome = NULL, failure_class = NULL,
		    failure_message = NULL,
		    ready_deadline_at = LEAST(c.window_close_at, GREATEST(a.ready_deadline_at, $4)),
		    version = a.version + 1
		FROM campaigns AS c
		WHERE a.id = $1 AND a.version = $2 AND a.generation=$3-1 AND c.id = a.campaign_id
		  AND c.state NOT IN ('archived', 'discarded')
		  AND a.outcome IS DISTINCT FROM 'destroyed'
	`, assignmentID, expectedVersion, nextGeneration, readyDeadlineAt)
	if err != nil {
		return false, fmt.Errorf("postgres: commit reset: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	if err := recordResetGeneration(ctx, tx, assignmentID, nextGeneration, ""); err != nil {
		return false, err
	}
	if err := s.rotateFlagInstances(ctx, tx, assignmentID, nextGeneration); err != nil {
		return false, err
	}
	if _, err := claimSubnet(ctx, tx, assignmentID, nextGeneration); err != nil {
		return false, err
	}
	event := reconcile.NewRebuildEvent(assignmentID, time.Now(), nextGeneration)
	event.Reason = "manual_reset"
	if err := appendAssignmentEvent(ctx, tx, event); err != nil {
		return false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("postgres: commit reset: %w", err)
	}
	return true, nil
}

package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/app/activate"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// ActivateAssignment is retained for non-HTTP callers; all activation paths
// receive the same bounded readiness window and transaction semantics.
func (r *AssignmentRepository) ActivateAssignment(ctx context.Context, campaignID, teamID, id string) ([]string, error) {
	return r.ActivateAssignmentWithDeadline(ctx, campaignID, teamID, id, time.Now().Add(30*time.Minute))
}

func (r *AssignmentRepository) ActivateAssignmentWithDeadline(ctx context.Context, campaignID, teamID, id string, deadline time.Time) ([]string, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	// Match lifecycle's campaign-before-assignment ordering. Team row locks
	// serialize concurrent switches even when they select different targets.
	var state, mode string
	var maxActive int
	var closes time.Time
	err = tx.QueryRow(ctx, `SELECT state,window_close_at,mode,max_active_per_team FROM campaigns WHERE id=$1 FOR NO KEY UPDATE`, campaignID).Scan(&state, &closes, &mode, &maxActive)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, campaign.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if mode != "offensive" && mode != "adversarial" {
		return nil, activate.ErrUnavailable
	}
	switch campaign.State(state) {
	case campaign.StateDraft, campaign.StateCommitted:
		return nil, activate.ErrNotStarted
	case campaign.StateClosed:
		return nil, activate.ErrClosed
	case campaign.StateArchived:
		return nil, activate.ErrArchived
	case campaign.StateOpen:
	default:
		return nil, activate.ErrUnavailable
	}
	if !closes.After(time.Now()) {
		return nil, activate.ErrExpired
	}
	var resetting bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM reset_requests rr JOIN assignment_match_scope m ON m.assignment_id=rr.assignment_id JOIN match_seats red ON red.match_id=m.id AND red.role='red' WHERE red.campaign_id=$1 AND red.team_id=$2 AND rr.status IN ('pending','running','rebuilding'))`, campaignID, teamID).Scan(&resetting); err != nil {
		return nil, err
	}
	if resetting {
		return nil, activate.ErrResetting
	}
	var lockedTeam string
	err = tx.QueryRow(ctx, `SELECT team_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR UPDATE`, campaignID, teamID).Scan(&lockedTeam)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, campaign.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT a.id,a.active,a.outcome,cs.ordinal,a.admin_paused,a.retired_at IS NOT NULL FROM assignments a
 JOIN assignment_match_scope m ON m.assignment_id=a.id
 JOIN match_seats red ON red.match_id=m.id AND red.role='red'
 JOIN campaign_scenarios cs ON cs.campaign_id=a.campaign_id AND cs.revision_id=a.revision_id
 WHERE a.campaign_id=$1 AND red.team_id=$2 ORDER BY a.id FOR UPDATE OF a`, campaignID, teamID)
	if err != nil {
		return nil, err
	}
	type activeEnvironment struct {
		id      string
		ordinal int
	}
	var activeEnvironments []activeEnvironment
	var suspended []string
	var found, alreadyActive, targetPaused, targetRetired bool
	var targetOutcome *string
	for rows.Next() {
		var rowID string
		var active, paused, retired bool
		var outcome *string
		var ordinal int
		if err := rows.Scan(&rowID, &active, &outcome, &ordinal, &paused, &retired); err != nil {
			rows.Close()
			return nil, err
		}
		if rowID == id {
			found = true
			alreadyActive = active
			targetOutcome = outcome
			targetPaused = paused
			targetRetired = retired
		} else if active && !retired {
			activeEnvironments = append(activeEnvironments, activeEnvironment{rowID, ordinal})
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, campaign.ErrNotFound
	}
	if targetRetired {
		return nil, activate.ErrRetired
	}
	if targetPaused {
		return nil, activate.ErrPaused
	}
	if targetOutcome != nil && *targetOutcome == "destroyed" {
		return nil, activate.ErrDestroyed
	}
	if err = requireRelease(ctx, tx, id); err != nil {
		return nil, err
	}
	if alreadyActive {
		return nil, tx.Commit(ctx)
	}
	if overflow := len(activeEnvironments) - maxActive + 1; overflow > 0 {
		sort.Slice(activeEnvironments, func(i, j int) bool {
			if activeEnvironments[i].ordinal == activeEnvironments[j].ordinal {
				return activeEnvironments[i].id < activeEnvironments[j].id
			}
			return activeEnvironments[i].ordinal < activeEnvironments[j].ordinal
		})
		for _, environment := range activeEnvironments[:overflow] {
			suspended = append(suspended, environment.id)
		}
	}
	if deadline.IsZero() {
		deadline = time.Now().Add(30 * time.Minute)
	}
	if deadline.After(closes) {
		deadline = closes
	}
	// Failed assignments retain their failure and budget; only an explicit
	// administrator reset can retry them. Ready belongs to the previous run.
	_, err = tx.Exec(ctx, `UPDATE assignments SET active=true,ready_deadline_at=$2,
 outcome=CASE WHEN outcome='ready' THEN NULL ELSE outcome END,
 failure_class=CASE WHEN outcome='ready' THEN NULL ELSE failure_class END,
 failure_message=CASE WHEN outcome='ready' THEN NULL ELSE failure_message END,
 intent_revision=intent_revision+1,version=version+1 WHERE id=$1`, id, deadline)
	if err != nil {
		return nil, fmt.Errorf("activate assignment: %w", err)
	}
	if len(suspended) > 0 {
		if _, err = tx.Exec(ctx, `UPDATE assignments SET active=false,suspend_pending=true,suspend_revision=intent_revision+1,intent_revision=intent_revision+1,version=version+1 WHERE id=ANY($1)`, suspended); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `UPDATE access_leases SET revoked_at=COALESCE(revoked_at,now()) WHERE assignment_id=ANY($1) AND deregistered_at IS NULL`, suspended); err != nil {
			return nil, err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM provisioned_packages WHERE assignment_id=ANY($1)`, suspended); err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	return suspended, nil
}

// CompleteSuspend acknowledges only a fully finished external teardown. The
// marker survives reactivation and controller restarts until this CAS succeeds.
func (r *AssignmentRepository) CompleteSuspend(ctx context.Context, id string, version int64) (bool, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	if err = lockAssignmentLifecycle(ctx, tx, id); err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `UPDATE assignments SET suspend_pending=false,version=version+1 WHERE id=$1 AND version=$2 AND suspend_pending`, id, version)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, nil
	}
	return true, tx.Commit(ctx)
}

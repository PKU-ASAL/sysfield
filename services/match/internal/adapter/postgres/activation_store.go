package postgres

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/activate"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/jackc/pgx/v5"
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
	if (mode != "offensive" && mode != "adversarial") || state != "open" || !closes.After(time.Now()) {
		return nil, activate.ErrUnavailable
	}
	var resetting bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM reset_requests WHERE assignment_id=$1 AND status IN ('pending','running','rebuilding'))`, id).Scan(&resetting); err != nil {
		return nil, err
	}
	if resetting {
		return nil, activate.ErrUnavailable
	}
	var lockedTeam string
	err = tx.QueryRow(ctx, `SELECT team_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR UPDATE`, campaignID, teamID).Scan(&lockedTeam)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, campaign.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT a.id,a.active,a.outcome,cs.ordinal,a.admin_paused FROM assignments a
 JOIN assignment_match_scope m ON m.assignment_id=a.id
 JOIN match_seats red ON red.match_id=m.id AND red.role='red'
 JOIN campaign_scenarios cs ON cs.campaign_id=a.campaign_id AND cs.revision_id=a.revision_id
 WHERE a.campaign_id=$1 AND red.team_id=$2 AND a.retired_at IS NULL ORDER BY a.id FOR UPDATE OF a`, campaignID, teamID)
	if err != nil {
		return nil, err
	}
	type activeEnvironment struct {
		id      string
		ordinal int
	}
	var activeEnvironments []activeEnvironment
	var suspended []string
	var found, alreadyActive, targetPaused bool
	var targetOutcome *string
	for rows.Next() {
		var rowID string
		var active, paused bool
		var outcome *string
		var ordinal int
		if err := rows.Scan(&rowID, &active, &outcome, &ordinal, &paused); err != nil {
			rows.Close()
			return nil, err
		}
		if rowID == id {
			found = true
			alreadyActive = active
			targetOutcome = outcome
			targetPaused = paused
		} else if active {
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
	var quarantined bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM assignment_generations g
 JOIN assignments a ON a.id=g.assignment_id AND a.generation=g.generation
 WHERE g.assignment_id=$1 AND g.quarantined_at IS NOT NULL AND g.quarantine_cleared_at IS NULL)`, id).Scan(&quarantined); err != nil {
		return nil, err
	}
	if quarantined {
		return nil, activate.ErrQuarantined
	}
	if targetPaused {
		return nil, activate.ErrUnavailable
	}
	if targetOutcome != nil && *targetOutcome == "destroyed" {
		return nil, activate.ErrUnavailable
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
	credentialAssignments := append([]string{id}, suspended...)
	if _, err = tx.Exec(ctx, `UPDATE api_credentials SET revoked_at=COALESCE(revoked_at,now())
 WHERE assignment_id=ANY($1) AND revoked_at IS NULL AND scopes @> ARRAY[$2]::text[]`, credentialAssignments, authorization.FlagSubmit); err != nil {
		return nil, err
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
	// A previously abandoned reset leaves its generation quarantined until the
	// worker finally produces release evidence. Clearing that marker does not
	// imply a reset succeeded; it only allows a later explicit activation/reset.
	if _, err = tx.Exec(ctx, `UPDATE assignment_generations SET quarantine_cleared_at=now()
 WHERE assignment_id=$1 AND generation=(SELECT generation FROM assignments WHERE id=$1)
   AND quarantined_at IS NOT NULL AND quarantine_cleared_at IS NULL`, id); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

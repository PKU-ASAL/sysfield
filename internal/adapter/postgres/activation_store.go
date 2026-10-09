package postgres

import (
	"context"
	"errors"
	"fmt"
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
	var closes time.Time
	err = tx.QueryRow(ctx, `SELECT state,window_close_at,mode FROM campaigns WHERE id=$1 FOR NO KEY UPDATE`, campaignID).Scan(&state, &closes, &mode)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, campaign.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if mode != "offensive" || state != "open" || !closes.After(time.Now()) {
		return nil, activate.ErrUnavailable
	}
	var resetting bool
	if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM reset_requests rr JOIN matches m ON m.assignment_id=rr.assignment_id JOIN match_seats ms ON ms.match_id=m.id WHERE ms.campaign_id=$1 AND (ms.team_id=$2 OR ms.team_id IN (SELECT ts.team_id FROM matches tm JOIN match_seats ts ON ts.match_id=tm.id WHERE tm.assignment_id=$3)) AND rr.status IN ('pending','running','rebuilding'))`, campaignID, teamID, id).Scan(&resetting); err != nil {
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
	rows, err := tx.Query(ctx, `SELECT a.id,a.active,a.outcome FROM assignments a
 JOIN matches m ON m.assignment_id=a.id AND m.finalized
 JOIN match_seats red ON red.match_id=m.id AND red.role='red'
 WHERE a.campaign_id=$1 AND red.team_id=$2 ORDER BY a.id FOR UPDATE OF a`, campaignID, teamID)
	if err != nil {
		return nil, err
	}
	var suspended []string
	var found, alreadyActive bool
	var targetOutcome *string
	for rows.Next() {
		var rowID string
		var active bool
		var outcome *string
		if err := rows.Scan(&rowID, &active, &outcome); err != nil {
			rows.Close()
			return nil, err
		}
		if rowID == id {
			found = true
			alreadyActive = active
			targetOutcome = outcome
		} else if active {
			suspended = append(suspended, rowID)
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
	if targetOutcome != nil && *targetOutcome == "destroyed" {
		return nil, activate.ErrUnavailable
	}
	// An offensive red switch must not evict another red's match merely because
	// they share an observing blue. Reject the target until that slot is free.
	var partnerBusy bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(
 SELECT 1 FROM matches target JOIN match_seats participant ON participant.match_id=target.id
 JOIN match_seats other ON other.campaign_id=participant.campaign_id AND other.team_id=participant.team_id
 JOIN matches om ON om.id=other.match_id JOIN assignments oa ON oa.id=om.assignment_id
 JOIN match_seats red ON red.match_id=om.id AND red.role='red'
 WHERE target.assignment_id=$1 AND oa.active AND oa.id<>$1 AND red.team_id<>$2)`, id, teamID).Scan(&partnerBusy)
	if err != nil {
		return nil, err
	}
	if partnerBusy {
		return nil, activate.ErrUnavailable
	}
	if alreadyActive {
		return nil, tx.Commit(ctx)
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

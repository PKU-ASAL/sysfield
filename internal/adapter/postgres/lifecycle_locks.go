package postgres

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
)

// lockAssignmentLifecycle orders locks after any allocator advisory lock:
// campaign, team, assignment. Campaign SHARE blocks archive until the entire
// guarded write commits; team UPDATE serializes a switch with grants/resets.
// Identity columns are immutable after assignment creation.
func lockAssignmentLifecycle(ctx context.Context, tx pgx.Tx, id string) error {
	var campaignID string
	if err := tx.QueryRow(ctx, `SELECT campaign_id FROM assignments WHERE id=$1`, id).Scan(&campaignID); err != nil {
		return err
	}
	var locked string
	if err := tx.QueryRow(ctx, `SELECT id FROM campaigns WHERE id=$1 FOR SHARE`, campaignID).Scan(&locked); err != nil {
		return err
	}
	if err := lockMatchParticipants(ctx, tx, id, "UPDATE"); err != nil {
		return err
	}

	return tx.QueryRow(ctx, `SELECT id FROM assignments WHERE id=$1 FOR UPDATE`, id).Scan(&locked)
}

// lockAssignmentOwnership orders read ownership locks before callers lock the
// assignment. SHARE permits parallel scoring/credential reads while preventing
// a switch or membership change from acquiring team UPDATE in the opposite order.
func lockAssignmentOwnership(ctx context.Context, tx pgx.Tx, id string) error {
	var campaignID, locked string
	if err := tx.QueryRow(ctx, `SELECT campaign_id FROM assignments WHERE id=$1`, id).Scan(&campaignID); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT id FROM campaigns WHERE id=$1 FOR SHARE`, campaignID).Scan(&locked); err != nil {
		return err
	}
	return lockMatchParticipants(ctx, tx, id, "SHARE")
}

// Seat identity is immutable after finalization. Lock all participants in a
// stable order before locking the target assignment, including both teams.
func lockMatchParticipants(ctx context.Context, tx pgx.Tx, id, mode string) error {
	rows, err := tx.Query(ctx, `SELECT t.team_id FROM campaign_teams t
 JOIN match_seats s ON s.campaign_id=t.campaign_id AND s.team_id=t.team_id
 JOIN matches m ON m.id=s.match_id WHERE m.assignment_id=$1 AND m.finalized
 ORDER BY t.team_id FOR `+mode+` OF t`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if count < 1 || count > 2 {
		return fmt.Errorf("assignment has no valid finalized participant scope")
	}
	return nil
}

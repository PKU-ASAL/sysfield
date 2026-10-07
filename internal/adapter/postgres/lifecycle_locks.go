package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
)

// lockAssignmentLifecycle orders locks after any allocator advisory lock:
// campaign, team, assignment. Campaign SHARE blocks archive until the entire
// guarded write commits; team UPDATE serializes a switch with grants/resets.
// Identity columns are immutable after assignment creation.
func lockAssignmentLifecycle(ctx context.Context, tx pgx.Tx, id string) error {
	var campaignID, teamID string
	if err := tx.QueryRow(ctx, `SELECT campaign_id,team_id FROM assignments WHERE id=$1`, id).Scan(&campaignID, &teamID); err != nil {
		return err
	}
	var locked string
	if err := tx.QueryRow(ctx, `SELECT id FROM campaigns WHERE id=$1 FOR SHARE`, campaignID).Scan(&locked); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT team_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR UPDATE`, campaignID, teamID).Scan(&locked); err != nil {
		return err
	}
	return tx.QueryRow(ctx, `SELECT id FROM assignments WHERE id=$1 FOR UPDATE`, id).Scan(&locked)
}

// lockAssignmentOwnership orders read ownership locks before callers lock the
// assignment. SHARE permits parallel scoring/credential reads while preventing
// a switch or membership change from acquiring team UPDATE in the opposite order.
func lockAssignmentOwnership(ctx context.Context, tx pgx.Tx, id string) error {
	var campaignID, teamID, locked string
	if err := tx.QueryRow(ctx, `SELECT campaign_id,team_id FROM assignments WHERE id=$1`, id).Scan(&campaignID, &teamID); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT id FROM campaigns WHERE id=$1 FOR SHARE`, campaignID).Scan(&locked); err != nil {
		return err
	}
	return tx.QueryRow(ctx, `SELECT team_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR SHARE`, campaignID, teamID).Scan(&locked)
}

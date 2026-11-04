package postgres

import (
	"context"
	"errors"
	"fmt"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"github.com/jackc/pgx/v5"
)

// SetObserver changes the current read-only Match grant. Fixed Match seats
// remain immutable; observation reads and tokens recheck this binding.
func (s *CampaignRepository) SetObserver(ctx context.Context, campaignID, groupID, blueTeamID string) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var state, mode string
	if err := tx.QueryRow(ctx, `SELECT state,mode FROM campaigns WHERE id=$1 FOR UPDATE`, campaignID).Scan(&state, &mode); err != nil {
		return err
	}
	if mode != "offensive" || state != "committed" && state != "open" {
		return fmt.Errorf("observer binding requires a committed or open offensive campaign")
	}
	var redTeamID string
	if err := tx.QueryRow(ctx, `SELECT red_team_id FROM matches WHERE campaign_id=$1 AND id=$2 FOR UPDATE`, campaignID, groupID).Scan(&redTeamID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return query.ErrNotFound
		}
		return err
	}
	if blueTeamID != "" {
		if blueTeamID == redTeamID {
			return fmt.Errorf("observer must differ from red team")
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2)`, campaignID, blueTeamID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return fmt.Errorf("observer is not a campaign team")
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM match_observers WHERE match_id=$1`, groupID); err != nil {
		return err
	}
	if blueTeamID != "" {
		if _, err := tx.Exec(ctx, `INSERT INTO match_observers(match_id,campaign_id,team_id) VALUES($1,$2,$3)`, groupID, campaignID, blueTeamID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

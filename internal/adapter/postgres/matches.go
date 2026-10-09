package postgres

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// persistOffensiveMatch is the sole pairing creation path used by enrollment.
// Blue/shared enrollment is enabled only when seat authorization and coordination
// replace the current team scope; this method never creates a second environment.
func persistOffensiveMatch(ctx context.Context, tx pgx.Tx, a campaign.Assignment) error {
	var mode string
	if err := tx.QueryRow(ctx, `SELECT mode FROM campaigns WHERE id=$1 FOR SHARE`, a.CampaignID).Scan(&mode); err != nil {
		return err
	}
	if mode != string(campaign.ModeOffensive) {
		return fmt.Errorf("shared pairing creation requires seat-aware enrollment")
	}
	// Assignment IDs are unique and immutable; prefixed identities are stable on retry.
	id := "match-" + a.ID
	m := campaign.Match{ID: id, CampaignID: a.CampaignID, AssignmentID: a.ID, Finalized: true, Seats: []campaign.MatchSeat{{ID: id + "-red", CampaignID: a.CampaignID, TeamID: a.TeamID, Role: campaign.SeatRed}}}
	if err := m.Validate(campaign.ModeOffensive); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,assignment_id) VALUES($1,$2,$3) ON CONFLICT(id) DO NOTHING`, id, a.CampaignID, a.ID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 1 {
		if _, err := tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,'red')`, m.Seats[0].ID, id, a.CampaignID, a.TeamID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE matches SET finalized=true WHERE id=$1`, id); err != nil {
			return err
		}
	}
	var consistent bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM matches m JOIN match_seats s ON s.match_id=m.id JOIN assignments a ON a.id=m.assignment_id WHERE m.id=$1 AND m.campaign_id=$2 AND m.assignment_id=$3 AND s.id=$4 AND s.team_id=$5 AND s.role='red' AND a.team_id=$5)`, id, a.CampaignID, a.ID, m.Seats[0].ID, a.TeamID).Scan(&consistent); err != nil {
		return err
	}
	if !consistent {
		return fmt.Errorf("pairing retry conflicts with existing ownership")
	}
	return nil
}

func (s *CampaignRepository) ListMatches(ctx context.Context, campaignID string) ([]campaign.Match, error) {
	rows, err := s.pool.Query(ctx, `SELECT m.id,m.campaign_id,m.assignment_id,m.finalized,s.id,s.team_id,s.role
 FROM matches m JOIN match_seats s ON s.match_id=m.id WHERE m.campaign_id=$1 ORDER BY m.id,s.role`, campaignID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []campaign.Match{}
	for rows.Next() {
		var m campaign.Match
		var seat campaign.MatchSeat
		if err := rows.Scan(&m.ID, &m.CampaignID, &m.AssignmentID, &m.Finalized, &seat.ID, &seat.TeamID, &seat.Role); err != nil {
			return nil, err
		}
		seat.CampaignID = m.CampaignID
		if len(out) == 0 || out[len(out)-1].ID != m.ID {
			out = append(out, m)
		}
		out[len(out)-1].Seats = append(out[len(out)-1].Seats, seat)
	}
	return out, rows.Err()
}

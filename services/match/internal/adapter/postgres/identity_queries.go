package postgres

import (
	"context"
	"errors"
	"fmt"
	"github.com/jackc/pgx/v5"
)

func (r *IdentityRepository) TeamName(ctx context.Context, campaignID, teamID string) (string, error) {
	var name string
	err := r.pool.QueryRow(ctx, `
		SELECT name FROM campaign_teams WHERE campaign_id = $1 AND team_id = $2
	`, campaignID, teamID).Scan(&name)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("postgres: team name: %w", err)
	}
	return name, nil
}

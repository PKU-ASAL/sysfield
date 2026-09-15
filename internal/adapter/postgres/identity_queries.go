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

func (r *IdentityRepository) UpsertUsers(ctx context.Context, users []UserProfile) error {
	if len(users) == 0 {
		return nil
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("postgres: begin upsert users: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck

	for _, u := range users {
		if _, err := tx.Exec(ctx, `
			INSERT INTO users (student_id, name)
			VALUES ($1, $2)
			ON CONFLICT (student_id) DO UPDATE
				SET name = COALESCE(NULLIF(users.name, ''), EXCLUDED.name)
		`, u.StudentID, u.Name); err != nil {
			return fmt.Errorf("postgres: upsert user %s: %w", u.StudentID, err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("postgres: commit upsert users: %w", err)
	}
	return nil
}

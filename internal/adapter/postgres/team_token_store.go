package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TeamTokenStore persists the CTFd captain token and flag→challenge mapping the
// contestant-package assembly obtains from the CTFd access plugin. The agent
// must not hold these (it only holds the contestant token); submit reads them
// back here to score against CTFd.
type TeamTokenStore struct {
	pool *pgxpool.Pool
}

// NewTeamTokenStore builds a TeamTokenStore over an already-connected pool.
func NewTeamTokenStore(pool *pgxpool.Pool) *TeamTokenStore {
	return &TeamTokenStore{pool: pool}
}

// TeamToken is one row read back: the CTFd captain token plus the
// flag_name → challenge_id map submit needs to score.
type TeamToken struct {
	Token      string
	Challenges map[string]int
}

// SaveTeamToken upserts one assignment's team token and challenge map. It is
// idempotent — re-granting access refreshes the same row.
func (s *TeamTokenStore) SaveTeamToken(ctx context.Context, assignmentID, token string, challenges map[string]int) error {
	raw, err := json.Marshal(challenges)
	if err != nil {
		return fmt.Errorf("postgres: marshal challenges %s: %w", assignmentID, err)
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO team_tokens (assignment_id, team_token, challenges)
		VALUES ($1, $2, $3)
		ON CONFLICT (assignment_id) DO UPDATE
		SET team_token = EXCLUDED.team_token, challenges = EXCLUDED.challenges
	`, assignmentID, token, raw)
	if err != nil {
		return fmt.Errorf("postgres: save team token %s: %w", assignmentID, err)
	}
	return nil
}

// GetTeamToken reads one assignment's team token and challenge map, or
// ErrNotFound when none was saved (the package was never assembled).
func (s *TeamTokenStore) GetTeamToken(ctx context.Context, assignmentID string) (TeamToken, error) {
	var (
		out TeamToken
		raw []byte
	)
	err := s.pool.QueryRow(ctx, `
		SELECT team_token, challenges
		FROM team_tokens
		WHERE assignment_id = $1
	`, assignmentID).Scan(&out.Token, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return TeamToken{}, ErrNotFound
	}
	if err != nil {
		return TeamToken{}, fmt.Errorf("postgres: get team token %s: %w", assignmentID, err)
	}
	if err := json.Unmarshal(raw, &out.Challenges); err != nil {
		return TeamToken{}, fmt.Errorf("postgres: decode challenges %s: %w", assignmentID, err)
	}
	return out, nil
}

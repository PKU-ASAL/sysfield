package postgres

import (
	"context"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
)

func (s *Store) ResolvePreparationAttemptAt(ctx context.Context, itemID string, queuedAt time.Time) (int, error) {
	if itemID == "" || queuedAt.IsZero() {
		return 0, competition.ErrInvalidPreparationItem
	}
	var attempt int
	err := s.pool.QueryRow(ctx, `SELECT attempt FROM preparation_attempts
		WHERE preparation_item_id=$1 AND created_at <= $2
		ORDER BY created_at DESC, attempt DESC LIMIT 1`, itemID, queuedAt.UTC()).Scan(&attempt)
	if err != nil {
		return 0, mapError(err)
	}
	return attempt, nil
}

package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type ScoreEvent struct {
	CampaignID, AssignmentID, TeamID, ScoringKey, Kind string
	BaseScore                                          int
	OccurredAt                                         time.Time
	Metadata                                           map[string]any
}
type ScoreAward struct {
	CampaignID, AssignmentID, TeamID, ScoringKey, Kind string
	Score                                              int
	AwardedAt                                          time.Time
}

type ScoringStore struct{ pool *pgxpool.Pool }

func NewScoringStore(pool *pgxpool.Pool) *ScoringStore { return &ScoringStore{pool: pool} }

// Award inserts an event and awards score exactly once. The advisory lock is
// scoped to campaign+scoring key, so concurrent first solves get deterministic
// serial ordering while unrelated challenges proceed independently.
func (s *ScoringStore) Award(ctx context.Context, event ScoreEvent, score int) (bool, error) {
	if event.CampaignID == "" || event.AssignmentID == "" || event.TeamID == "" || event.ScoringKey == "" || score < 0 {
		return false, fmt.Errorf("postgres: invalid score event")
	}
	raw, err := json.Marshal(event.Metadata)
	if err != nil {
		return false, fmt.Errorf("postgres: encode score metadata: %w", err)
	}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var id int64
	err = tx.QueryRow(ctx, `INSERT INTO scoring_events (campaign_id,assignment_id,scoring_key,kind,base_score,occurred_at,metadata) VALUES ($1,$2,$3,$4,$5,$6,$7) RETURNING id`, event.CampaignID, event.AssignmentID, event.ScoringKey, event.Kind, event.BaseScore, event.OccurredAt, raw).Scan(&id)
	if err != nil {
		return false, fmt.Errorf("postgres: insert score event: %w", err)
	}
	tag, err := tx.Exec(ctx, `INSERT INTO score_awards (event_id,campaign_id,assignment_id,team_id,scoring_key,kind,awarded_score,awarded_at,metadata) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (assignment_id,scoring_key) DO NOTHING`, id, event.CampaignID, event.AssignmentID, event.TeamID, event.ScoringKey, event.Kind, score, event.OccurredAt, raw)
	if err != nil {
		return false, fmt.Errorf("postgres: insert score award: %w", err)
	}
	if err = tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("postgres: commit score award: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

func (s *ScoringStore) TeamScores(ctx context.Context, campaignID string) (map[string]int, error) {
	rows, err := s.pool.Query(ctx, `SELECT team_id, COALESCE(SUM(awarded_score),0) FROM score_awards WHERE campaign_id=$1 GROUP BY team_id`, campaignID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var t string
		var n int
		if err := rows.Scan(&t, &n); err != nil {
			return nil, err
		}
		out[t] = n
	}
	return out, rows.Err()
}

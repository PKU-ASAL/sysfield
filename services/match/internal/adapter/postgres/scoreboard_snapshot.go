package postgres

import (
	"context"
	"github.com/jackc/pgx/v5"
	"time"
)

type ScoreboardAward struct {
	CampaignID, TeamID string
	AwardedAt          time.Time
	Score              int
}
type ScoreboardSnapshot struct {
	At     time.Time
	Teams  []Standing
	Awards []ScoreboardAward
}

// ScoreboardSnapshot reads two bounded-by-campaign data sets in one MVCC snapshot.
// No queries depend on the number of teams. Transactions end before projection.
func (s *ScoringStore) ScoreboardSnapshot(ctx context.Context, campaignID string) (ScoreboardSnapshot, error) {
	out := ScoreboardSnapshot{Teams: []Standing{}, Awards: []ScoreboardAward{}}
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return out, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SET LOCAL statement_timeout='5s'`); err != nil {
		return out, err
	}
	// Establish the MVCC snapshot and timestamp before either data query.
	if err = tx.QueryRow(ctx, `SELECT statement_timestamp(),pg_current_snapshot()::text`).Scan(&out.At, new(string)); err != nil {
		return out, err
	}
	rows, err := tx.Query(ctx, `SELECT t.campaign_id,t.team_id,t.name FROM campaign_teams t
 WHERE ($1='' OR t.campaign_id=$1) AND EXISTS
 (SELECT 1 FROM match_seats seat WHERE seat.campaign_id=t.campaign_id AND seat.team_id=t.team_id AND seat.role='red')
 ORDER BY t.campaign_id,t.team_id`, campaignID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var team Standing
		if err = rows.Scan(&team.CampaignID, &team.TeamID, &team.TeamName); err != nil {
			rows.Close()
			return out, err
		}
		out.Teams = append(out.Teams, team)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	rows, err = tx.Query(ctx, `SELECT a.campaign_id,a.team_id,a.awarded_at,a.awarded_score FROM included_score_awards a
 WHERE ($1='' OR a.campaign_id=$1) AND EXISTS
 (SELECT 1 FROM match_seats seat WHERE seat.campaign_id=a.campaign_id AND seat.team_id=a.team_id AND seat.role='red')
 ORDER BY a.campaign_id,a.team_id,a.awarded_at,a.event_id`, campaignID)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		var award ScoreboardAward
		if err = rows.Scan(&award.CampaignID, &award.TeamID, &award.AwardedAt, &award.Score); err != nil {
			rows.Close()
			return out, err
		}
		out.Awards = append(out.Awards, award)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return out, err
	}
	return out, tx.Commit(ctx)
}

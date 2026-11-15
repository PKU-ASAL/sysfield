package dashboards

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
)

// InternalScoreboard adapts the immutable award ledger to the dashboard model.
type InternalScoreboard struct{ store *postgres.ScoringStore }

func NewInternalScoreboard(store *postgres.ScoringStore) *InternalScoreboard {
	return &InternalScoreboard{store: store}
}

func (s *InternalScoreboard) Standings(ctx context.Context, campaignID string) ([]Standing, error) {
	snapshot, err := s.Snapshot(ctx, campaignID)
	if err != nil {
		return nil, err
	}
	out := make([]Standing, 0, len(snapshot.Teams))
	for _, team := range snapshot.Teams {
		out = append(out, team.Standing)
	}
	return out, nil
}

func (s *InternalScoreboard) buildStandings(rows []postgres.Standing) []Standing {
	out := make([]Standing, 0, len(rows))
	position, previousScore, previousReached := 0, -1, ""
	for _, row := range rows {
		reached := ""
		if row.ReachedAt != nil {
			reached = row.ReachedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")
		}
		if position == 0 || row.Score != previousScore || reached != previousReached {
			position = len(out) + 1
		}
		out = append(out, Standing{CampaignID: row.CampaignID, TeamID: row.TeamID, TeamName: row.TeamName, Name: row.TeamName, Score: row.Score, Pos: position, ReachedAt: row.ReachedAt})
		previousScore, previousReached = row.Score, reached
	}
	return out
}

func (s *InternalScoreboard) TeamSolves(ctx context.Context, campaignID, teamID string) ([]Solve, error) {
	points, err := s.store.TeamHistory(ctx, campaignID, teamID)
	if err != nil {
		return nil, err
	}
	out := make([]Solve, 0, len(points))
	for _, point := range points {
		out = append(out, Solve{Date: point.AwardedAt, Value: point.Score})
	}
	return out, nil
}

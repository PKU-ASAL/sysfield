package dashboards

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"sort"
	"time"
)

type TeamHistory struct {
	Standing Standing
	Solves   []Solve
}
type Snapshot struct {
	At    time.Time
	Teams []TeamHistory
}

func (s *InternalScoreboard) Snapshot(ctx context.Context, campaignID string) (Snapshot, error) {
	raw, err := s.store.ScoreboardSnapshot(ctx, campaignID)
	if err != nil {
		return Snapshot{}, err
	}
	return projectSnapshot(raw), nil
}

func projectSnapshot(raw postgres.ScoreboardSnapshot) Snapshot {
	out := Snapshot{At: raw.At, Teams: make([]TeamHistory, 0, len(raw.Teams))}
	type identity struct{ campaign, team string }
	positions := map[identity]int{}
	for _, t := range raw.Teams {
		positions[identity{t.CampaignID, t.TeamID}] = len(out.Teams)
		out.Teams = append(out.Teams, TeamHistory{Standing: Standing{CampaignID: t.CampaignID, TeamID: t.TeamID, TeamName: t.TeamName, Name: t.TeamName}, Solves: []Solve{}})
	}
	for _, a := range raw.Awards {
		i, ok := positions[identity{a.CampaignID, a.TeamID}]
		if !ok {
			continue
		}
		t := &out.Teams[i]
		t.Standing.Score += a.Score
		t.Solves = append(t.Solves, Solve{Date: a.AwardedAt, Value: a.Score})
	}
	for i := range out.Teams {
		t := &out.Teams[i]
		if t.Standing.Score == 0 {
			continue
		}
		total := 0
		for _, a := range t.Solves {
			total += a.Value
			if total == t.Standing.Score {
				at := a.Date
				t.Standing.ReachedAt = &at
				break
			}
		}
	}
	sort.Slice(out.Teams, func(i, j int) bool {
		a, b := out.Teams[i].Standing, out.Teams[j].Standing
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		if a.ReachedAt == nil && b.ReachedAt != nil {
			return false
		}
		if a.ReachedAt != nil && b.ReachedAt == nil {
			return true
		}
		if a.ReachedAt != nil && !a.ReachedAt.Equal(*b.ReachedAt) {
			return a.ReachedAt.Before(*b.ReachedAt)
		}
		if a.CampaignID != b.CampaignID {
			return a.CampaignID < b.CampaignID
		}
		return a.TeamID < b.TeamID
	})
	for i := range out.Teams {
		a := &out.Teams[i].Standing
		a.Pos = i + 1
		if i == 0 {
			continue
		}
		b := out.Teams[i-1].Standing
		if a.Score == b.Score && ((a.ReachedAt == nil && b.ReachedAt == nil) || (a.ReachedAt != nil && b.ReachedAt != nil && a.ReachedAt.Equal(*b.ReachedAt))) {
			a.Pos = b.Pos
		}
	}
	return out
}

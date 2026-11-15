package dashboards

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"testing"
	"time"
)

func TestSnapshotProjectsSameAwardsIntoTotalsAndHistory(t *testing.T) {
	at := time.Unix(100, 0)
	raw := postgres.ScoreboardSnapshot{At: at, Teams: []postgres.Standing{
		{CampaignID: "c", TeamID: "zero", TeamName: "Zero"},
		{CampaignID: "c", TeamID: "a", TeamName: "Same"},
		{CampaignID: "d", TeamID: "a", TeamName: "Same"},
	}, Awards: []postgres.ScoreboardAward{
		{CampaignID: "c", TeamID: "a", AwardedAt: at, Score: 40},
		{CampaignID: "c", TeamID: "a", AwardedAt: at.Add(time.Second), Score: 60},
		{CampaignID: "d", TeamID: "a", AwardedAt: at, Score: 100},
	}}
	got := projectSnapshot(raw)
	if len(got.Teams) != 3 || got.Teams[0].Standing.CampaignID != "d" || got.Teams[0].Standing.Pos != 1 || got.Teams[1].Standing.Pos != 2 {
		t.Fatalf("bad ranking: %+v", got)
	}
	for _, team := range got.Teams {
		total := 0
		for _, solve := range team.Solves {
			total += solve.Value
		}
		if total != team.Standing.Score {
			t.Fatal("history differs from total")
		}
	}
	if got.Teams[2].Standing.ReachedAt != nil || len(got.Teams[2].Solves) != 0 {
		t.Fatal("invented zero-team event")
	}
}

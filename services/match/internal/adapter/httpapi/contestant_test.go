package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/dashboards"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

type fakeScoreboard struct {
	rows []dashboards.Standing
}

func (f fakeScoreboard) Standings(context.Context) ([]dashboards.Standing, error) {
	return f.rows, nil
}

func (f fakeScoreboard) TeamSolves(context.Context, int) ([]dashboards.Solve, error) {
	return nil, nil
}

// 回归：内部计分账本的 standings 没有成员级分数（Members 恒空），
// /v1/contestant/scores 必须按 "[campaign] team" 展示名匹配队伍行，
// 否则会永远落到零值兜底。
func TestContestantScoresMatchesInternalStanding(t *testing.T) {
	s := &Server{scoreboard: fakeScoreboard{rows: []dashboards.Standing{
		{Pos: 1, Name: "[sc-l1] team-a", Score: 100},
		{Pos: 2, Name: "[sc-l1] team-b", Score: 50},
	}}}

	call := func(campaignID, teamID string) (int, contestantScore) {
		req := httptest.NewRequest(http.MethodGet, "/v1/contestant/scores", nil)
		ctx := authentication.WithPrincipal(req.Context(), identity.Principal{Kind: identity.Team, CampaignID: campaignID, TeamID: teamID})
		rec := httptest.NewRecorder()
		s.handleContestantScores(rec, req.WithContext(ctx))
		var got contestantScore
		if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		return rec.Code, got
	}

	code, got := call("sc-l1", "team-a")
	if code != http.StatusOK {
		t.Fatalf("status = %d, want 200", code)
	}
	if got.Pos != 1 || got.Score != 100 {
		t.Errorf("team-a: got %+v, want pos=1 score=100", got)
	}

	// 未上榜（还没有得分）的队伍：零值兜底，名字仍用展示名约定。
	_, got = call("sc-l1", "team-c")
	if got.Pos != 0 || got.Score != 0 || got.Name != "[sc-l1] team-c" {
		t.Errorf("team-c: got %+v, want zero row named [sc-l1] team-c", got)
	}
}

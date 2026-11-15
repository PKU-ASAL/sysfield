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

func (f fakeScoreboard) Snapshot(context.Context, string) (dashboards.Snapshot, error) {
	out := dashboards.Snapshot{}
	for _, row := range f.rows {
		out.Teams = append(out.Teams, dashboards.TeamHistory{Standing: row})
	}
	return out, nil
}

func (f fakeScoreboard) Standings(context.Context, string) ([]dashboards.Standing, error) {
	return f.rows, nil
}

func (f fakeScoreboard) TeamSolves(context.Context, string, string) ([]dashboards.Solve, error) {
	return nil, nil
}

// 回归：内部计分账本的 standings 没有成员级分数（Members 恒空），
// /v1/contestant/scores 必须按 "[campaign] team" 展示名匹配队伍行，
// 否则会永远落到零值兜底。
func TestContestantScoresMatchesInternalStanding(t *testing.T) {
	s := &Server{scoreboard: fakeScoreboard{rows: []dashboards.Standing{
		{Pos: 1, CampaignID: "sc-l1", TeamID: "team-a", TeamName: "Alpha", Name: "[sc-l1] team-a", Score: 100},
		{Pos: 2, CampaignID: "sc-l1", TeamID: "team-b", TeamName: "Beta", Name: "[sc-l1] team-b", Score: 50},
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
	if got.Pos != 0 || got.Score != 0 || got.TeamID != "team-c" || got.TeamName != "" {
		t.Errorf("team-c: got %+v, want zero row with explicit team identity", got)
	}
}

func TestCampaignScoreboardReRanksCampaignAndUsesTeamName(t *testing.T) {
	s := &Server{scoreboard: fakeScoreboard{rows: []dashboards.Standing{
		{Pos: 1, CampaignID: "other", TeamID: "x", TeamName: "Outside", Name: "[other] x", Score: 1000},
		{Pos: 8, CampaignID: "sc-l1", TeamID: "a", TeamName: "Alpha", Name: "[sc-l1] a", Score: 100},
		{Pos: 12, CampaignID: "sc-l1", TeamID: "b", TeamName: "Beta", Name: "[sc-l1] b", Score: 100},
		{Pos: 20, CampaignID: "sc-l1", TeamID: "c", TeamName: "Gamma", Name: "[sc-l1] c", Score: 50},
	}}}
	req := httptest.NewRequest(http.MethodGet, "/v1/scoreboard?campaign_id=sc-l1", nil)
	rec := httptest.NewRecorder()
	s.handleScoreboard(rec, req)
	var got scoreboardList
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusOK || len(got.Standings) != 3 {
		t.Fatalf("status=%d rows=%+v", rec.Code, got.Standings)
	}
	if got.Standings[0].Pos != 1 || got.Standings[1].Pos != 1 || got.Standings[2].Pos != 3 {
		t.Fatalf("campaign places = %v, want [1 1 3]", []int{got.Standings[0].Pos, got.Standings[1].Pos, got.Standings[2].Pos})
	}
	if got.Standings[0].TeamID != "a" || got.Standings[0].TeamName != "Alpha" || got.Standings[0].CampaignID != "sc-l1" {
		t.Fatalf("identity not explicit: %+v", got.Standings[0])
	}
}

func TestContestantScoreboardNamesAndHistoryUseTeamIdentity(t *testing.T) {
	s := &Server{scoreboard: fakeScoreboard{rows: []dashboards.Standing{
		{Pos: 1, CampaignID: "sc-l1", TeamID: "team-a", TeamName: "Alpha", Name: "[sc-l1] team-a", Score: 100, ReachedAt: nil},
	}}}
	req := httptest.NewRequest(http.MethodGet, "/v1/contestant/scoreboard", nil)
	req = req.WithContext(authentication.WithPrincipal(req.Context(), identity.Principal{Kind: identity.Team, CampaignID: "sc-l1", TeamID: "team-a"}))
	rec := httptest.NewRecorder()
	s.handleContestantScoreboard(rec, req)
	var got scoreboardList
	if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if len(got.Standings) != 1 || got.Standings[0].TeamName != "Alpha" {
		t.Fatalf("standings=%+v", got)
	}
}

// A snapshot handler must never fall back to N per-team history calls.
type snapshotOnlySource struct {
	fakeScoreboard
	scope string
	calls int
}

func (f *snapshotOnlySource) Snapshot(_ context.Context, scope string) (dashboards.Snapshot, error) {
	f.scope = scope
	f.calls++
	return dashboards.Snapshot{Teams: []dashboards.TeamHistory{{Standing: dashboards.Standing{CampaignID: scope, TeamID: "a", TeamName: "Alpha", Score: 10}, Solves: []dashboards.Solve{{Value: 10}}}}}, nil
}
func (f *snapshotOnlySource) Standings(context.Context, string) ([]dashboards.Standing, error) {
	panic("legacy standings query")
}
func (f *snapshotOnlySource) TeamSolves(context.Context, string, string) ([]dashboards.Solve, error) {
	panic("per-team query")
}
func TestContestantSnapshotIgnoresCallerCampaignAndUsesOneRead(t *testing.T) {
	source := &snapshotOnlySource{}
	s := &Server{scoreboard: source}
	req := httptest.NewRequest("GET", "/v1/contestant/scoreboard/snapshot?campaign_id=foreign", nil)
	req = req.WithContext(authentication.WithPrincipal(req.Context(), identity.Principal{Kind: identity.Team, CampaignID: "own", TeamID: "a"}))
	rec := httptest.NewRecorder()
	s.handleContestantScoreboardSnapshot(rec, req)
	var out scoreboardSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || source.calls != 1 || source.scope != "own" || out.CampaignID != "own" {
		t.Fatalf("unexpected scope/result %+v", out)
	}
	if len(out.Series) != 1 || out.Series[0].Points[0].Score != out.Standings[0].Score {
		t.Fatal("inconsistent response")
	}
	rec = httptest.NewRecorder()
	s.handleContestantScoreboardHistory(rec, req)
	if rec.Code != 200 || source.calls != 2 {
		t.Fatal("legacy history did not use batch snapshot")
	}
}

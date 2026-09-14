package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/ctfd"
	"github.com/pku-asal/cyberfield/internal/adapter/dashboards"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// fakeCTFDSource is an in-memory stand-in for the CTFd admin/access client.
type fakeCTFDSource struct {
	syncSpecs        []ctfd.ScenarioScoring
	syncErr          error
	challengeID      int
	bundle           ctfd.Bundle
	ensureCaptainErr error
	ensureCaptainGot struct {
		campaignID string
		teamID     string
		teamName   string
	}
}

func (f *fakeCTFDSource) EnsureScenario(_ context.Context, spec ctfd.ScenarioScoring) (map[string]int, error) {
	f.syncSpecs = append(f.syncSpecs, spec)
	return map[string]int{"flag": f.challengeID}, f.syncErr
}

func (f *fakeCTFDSource) ChallengeID(context.Context, string, string) (int, error) {
	return f.challengeID, nil
}

func (f *fakeCTFDSource) Access(context.Context, int, string, string) (ctfd.Bundle, error) {
	return f.bundle, nil
}

func (f *fakeCTFDSource) Attempt(context.Context, string, int, string) (string, error) {
	return "correct", nil
}

func (f *fakeCTFDSource) EnsureCaptain(_ context.Context, campaignID, teamID, teamName string) error {
	f.ensureCaptainGot.campaignID = campaignID
	f.ensureCaptainGot.teamID = teamID
	f.ensureCaptainGot.teamName = teamName
	return f.ensureCaptainErr
}

func doAuthRequest(t *testing.T, srv *Server, method, path, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		parts := strings.SplitN(token, "/", 2)
		if len(parts) != 2 {
			t.Fatal("invalid session fixture")
		}
		attachSession(srv, req, "contestant", parts[0], parts[1])
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestAddTeamReturnsIdentity(t *testing.T) {
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: nil, Builder: &fakeBuilder{addTeamID: "t-abc"}, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: testKey})

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns/spring25/teams", `{"name":"Team A"}`)
	require.Equal(t, http.StatusOK, rec.Code)

	var body addTeamResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "spring25", body.CampaignID)
	require.Equal(t, "t-abc", body.TeamID)
	require.NotContains(t, rec.Body.String(), `"token"`)
}

func TestAddTeamEnforcesLimit(t *testing.T) {
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: nil, Publisher: nil, Builder: &fakeBuilder{addTeamErr: buildcampaign.ErrTeamLimit}, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: testKey})

	rec := doRequest(t, srv, http.MethodPost, "/v1/campaigns/spring25/teams", `{}`)
	require.Equal(t, http.StatusConflict, rec.Code)
}

func TestContestantEndpointRequiresToken(t *testing.T) {
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil)
	rec := doAuthRequest(t, srv, http.MethodGet, "/v1/contestant/me", "", "")
	require.Equal(t, http.StatusUnauthorized, rec.Code)
}

func TestContestantMeReturnsOwnAssignments(t *testing.T) {
	srv := newServer(
		&fakeStore{
			teamName: "Team A",
			assignments: []postgres.AssignmentRow{
				{Assignment: campaign.Assignment{ID: "asg-1", CampaignID: "l1", TeamID: "team-a", ScenarioRevisionID: "rev1"}},
			},
		},
		&fakeObserver{status: &campaign.TopologyStatus{Phase: campaign.PhaseReady}},
		nil,
	)

	token := "l1/team-a"
	rec := doAuthRequest(t, srv, http.MethodGet, "/v1/contestant/me", token, "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body contestantMe
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "team-a", body.TeamID)
	require.Equal(t, "Team A", body.Name)
	require.Len(t, body.Assignments, 1)
}

func TestPackageAssemblesBundle(t *testing.T) {
	store := &fakeStore{assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{
		ID: "asg-1", CampaignID: "l1", TeamID: "team-a", ScenarioRevisionID: "rev1", Active: true,
	}}}
	ctfdSrc := &fakeCTFDSource{
		challengeID: 7,
		bundle: ctfd.Bundle{
			AssignmentID:    "asg-1",
			WireGuardConfig: "[Interface]",
			TeamToken:       "tok",
			Task:            "题面",
			Challenges:      []ctfd.ChallengeRef{{FlagName: "flag", ChallengeID: 7}},
		},
	}
	store.campaignDetail.Campaign = campaign.Campaign{State: campaign.StateOpen, WindowOpenAt: time.Now().Add(-time.Hour), WindowCloseAt: time.Now().Add(time.Hour)}
	srv := newServer(store, &fakeObserver{}, nil).WithContestantPackage(ctfdSrc, "http://cf", "http://ctfd")
	srv.scenarios = &fakeScenarioReader{}

	rec := doRequest(t, srv, http.MethodPost, "/v1/assignments/asg-1/provision", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body packageResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "[Interface]", body.WireGuardConfig)
	require.NotContains(t, rec.Body.String(), `"contestant_token"`)
}

func TestContestantPackageForbidsOtherTeam(t *testing.T) {
	store := &fakeStore{assignment: postgres.AssignmentRow{Assignment: campaign.Assignment{
		ID: "asg-1", CampaignID: "l1", TeamID: "team-b", ScenarioRevisionID: "rev1",
	}}}
	srv := newServer(store, &fakeObserver{}, nil).WithContestantPackage(&fakeCTFDSource{}, "http://cf", "http://ctfd")

	token := "l1/team-a"
	rec := doAuthRequest(t, srv, http.MethodPost, "/v1/contestant/assignments/asg-1/provision", token, "")
	require.Equal(t, http.StatusForbidden, rec.Code)
}

func TestContestantScoresFiltersToOwnTeam(t *testing.T) {
	store := &fakeStore{teamName: "Team A"}
	scoreboard := &fakeScoreboardSource{standings: []dashboards.Standing{
		{Pos: 1, Name: "[l1] Team A", Score: 300, Members: []dashboards.Member{{Name: "l1-team-a", Score: 300}}},
		{Pos: 2, Name: "[l1] Team B", Score: 100, Members: []dashboards.Member{{Name: "l1-team-b", Score: 100}}},
	}}
	srv := newServer(store, &fakeObserver{}, nil).WithDashboards(scoreboard, nil)

	token := "l1/team-a"
	rec := doAuthRequest(t, srv, http.MethodGet, "/v1/contestant/scores", token, "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body contestantScore
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, 300, body.Score)
}

func TestContestantScoreboardFiltersToOwnCampaign(t *testing.T) {
	store := &fakeStore{teamName: "Team A"}
	scoreboard := &fakeScoreboardSource{standings: []dashboards.Standing{
		{Pos: 1, Name: "[l1] Team A", Score: 300, Members: []dashboards.Member{{Name: "l1-team-a", Score: 300}}},
		{Pos: 2, Name: "[l1] Team B", Score: 100, Members: []dashboards.Member{{Name: "l1-team-b", Score: 100}}},
		{Pos: 3, Name: "[other] Team C", Score: 50, Members: []dashboards.Member{{Name: "other-team-c", Score: 50}}},
	}}
	srv := newServer(store, &fakeObserver{}, nil).WithDashboards(scoreboard, nil)

	token := "l1/team-a"
	rec := doAuthRequest(t, srv, http.MethodGet, "/v1/contestant/scoreboard", token, "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body scoreboardList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Standings, 2)
	require.Equal(t, "l1", body.Standings[0].CampaignID)
	require.Equal(t, "l1", body.Standings[1].CampaignID)
}

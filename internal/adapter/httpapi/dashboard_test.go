package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/dashboards"
	"github.com/stretchr/testify/require"
)

// fakeScoreboardSource is an in-memory stand-in for the CTFd leaderboard.
type fakeScoreboardSource struct {
	standings []dashboards.Standing
	solves    map[int][]dashboards.Solve
	err       error
}

func (f *fakeScoreboardSource) Standings(context.Context) ([]dashboards.Standing, error) {
	return f.standings, f.err
}

func (f *fakeScoreboardSource) TeamSolves(_ context.Context, accountID int) ([]dashboards.Solve, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.solves[accountID], nil
}

// fakeSlaSource is an in-memory stand-in for the Prometheus probe series.
type fakeSlaSource struct {
	series []dashboards.ProbeSeries
	err    error
}

func (f *fakeSlaSource) ProbeSeries(_ context.Context, _ string, _, _ time.Time, _ time.Duration) ([]dashboards.ProbeSeries, error) {
	return f.series, f.err
}

func TestScoreboardParsesCampaignPrefix(t *testing.T) {
	src := &fakeScoreboardSource{standings: []dashboards.Standing{
		{Pos: 1, Name: "[l1] Team A", Score: 300, Members: []dashboards.Member{{Name: "l1-team-a", Score: 300}}},
		{Pos: 2, Name: "No Prefix Team", Score: 10},
	}}
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil).WithDashboards(src, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/scoreboard", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body scoreboardList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Standings, 2)
	require.Equal(t, "l1", body.Standings[0].CampaignID)
	require.Equal(t, "", body.Standings[1].CampaignID, "a team name without a [campaign] prefix yields an empty campaign id")
	require.Equal(t, "l1-team-a", body.Standings[0].Members[0].Name)
}

func TestScoreboardUnconfiguredReturns503(t *testing.T) {
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/scoreboard", "")
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

func TestScoreboardHistoryAccumulatesSolves(t *testing.T) {
	src := &fakeScoreboardSource{
		standings: []dashboards.Standing{
			{Pos: 1, AccountID: 1, Name: "[l1] Team A"},
		},
		// Deliberately out of order: buildScoreSeries must sort by time.
		solves: map[int][]dashboards.Solve{
			1: {
				{Date: time.Unix(200, 0), Value: 50},
				{Date: time.Unix(100, 0), Value: 100},
			},
		},
	}
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil).WithDashboards(src, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/scoreboard/history", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body scoreboardHistory
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Series, 1)

	s := body.Series[0]
	require.Equal(t, "l1", s.CampaignID)
	require.Len(t, s.Points, 2)
	require.Equal(t, int64(100), s.Points[0].T, "solves must be ordered by time")
	require.Equal(t, 100, s.Points[0].Score)
	require.Equal(t, int64(200), s.Points[1].T)
	require.Equal(t, 150, s.Points[1].Score)
}

func TestScoreboardHistoryUnconfiguredReturns503(t *testing.T) {
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/scoreboard/history", "")
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

func TestSlaReturnsUptimeBarsGroupedByEnvironment(t *testing.T) {
	src := &fakeSlaSource{series: []dashboards.ProbeSeries{
		{
			Topology: "cf-l1-team-a-8595aa47-g0", Service: "web-http", Node: "web",
			Samples: []dashboards.Sample{{T: 1, Up: true}, {T: 2, Up: true}, {T: 3, Up: false}},
		},
	}}
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil).WithDashboards(nil, src)

	rec := doRequest(t, srv, http.MethodGet, "/v1/sla?campaign_id=l1", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body slaResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Equal(t, "l1", body.CampaignID)
	require.Equal(t, int64(3600), body.WindowSeconds)
	require.Len(t, body.Environments, 1)

	env := body.Environments[0]
	require.Equal(t, "team-a", env.TeamID)
	require.Len(t, env.Services, 1)
	require.Equal(t, "web-http", env.Services[0].Service)
	require.InDelta(t, 2.0/3.0, env.Services[0].Uptime, 0.0001)
	require.Equal(t, []slaSegment{
		{Up: true, DurationSeconds: 60},
		{Up: false, DurationSeconds: 30},
	}, env.Services[0].Segments)
}

func TestSlaRequiresCampaignID(t *testing.T) {
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil).WithDashboards(nil, &fakeSlaSource{})

	rec := doRequest(t, srv, http.MethodGet, "/v1/sla", "")
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

func TestSlaUnconfiguredReturns503(t *testing.T) {
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/sla?campaign_id=l1", "")
	require.Equal(t, http.StatusServiceUnavailable, rec.Code)
}

func TestCampaignIDFromTeamName(t *testing.T) {
	require.Equal(t, "l1", campaignIDFromTeamName("[l1] Team A"))
	require.Equal(t, "sc-l2-struts2-records", campaignIDFromTeamName("[sc-l2-struts2-records] X"))
	require.Equal(t, "", campaignIDFromTeamName("No Prefix"))
	require.Equal(t, "", campaignIDFromTeamName("[]"))
}

func TestParseTeamFromTopology(t *testing.T) {
	team, ok := parseTeamFromTopology("cf-l1-team-a-8595aa47-g0", "l1")
	require.True(t, ok)
	require.Equal(t, "team-a", team)

	// Campaign id may itself contain dashes; the prefix is unambiguous.
	team, ok = parseTeamFromTopology("cf-sc-l2-struts2-records-team-b-3bff448a-g1", "sc-l2-struts2-records")
	require.True(t, ok)
	require.Equal(t, "team-b", team)

	// A different campaign's topology is not this campaign's environment.
	_, ok = parseTeamFromTopology("cf-other-team-a-8595aa47-g0", "l1")
	require.False(t, ok)

	// A topology without the generation/short suffix fails the parse.
	_, ok = parseTeamFromTopology("cf-l1-team-a", "l1")
	require.False(t, ok)
}

func TestSlaIncludesRawKumaChecks(t *testing.T) {
	src := &fakeSlaSource{series: []dashboards.ProbeSeries{{Topology: "cf-l1-team-a-8595aa47-g0", Service: "web-http", Node: "web", Samples: []dashboards.Sample{{T: 100, Up: true}, {T: 130, Up: false}}}}}
	srv := newServer(&fakeStore{}, &fakeObserver{}, nil).WithDashboards(nil, src)
	rec := doRequest(t, srv, http.MethodGet, "/v1/sla?campaign_id=l1", "")
	require.Equal(t, http.StatusOK, rec.Code)
	var body slaResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Environments[0].Services[0].Checks, 2)
	require.Equal(t, int64(100), body.Environments[0].Services[0].Checks[0].Timestamp)
	require.Equal(t, "up", body.Environments[0].Services[0].Checks[0].Status)
	require.Equal(t, int64(130), body.Environments[0].Services[0].Checks[1].Timestamp)
	require.Equal(t, "down", body.Environments[0].Services[0].Checks[1].Status)
}

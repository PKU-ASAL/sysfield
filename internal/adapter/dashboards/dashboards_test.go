package dashboards_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/dashboards"
	"github.com/stretchr/testify/require"
)

func TestCTFdStandingsParsesScoreboard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v1/scoreboard", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"success": true,
			"data": [
				{"pos": 1, "name": "[l1] Team A", "score": 300, "members": [
					{"name": "l1-team-a", "score": 300}
				]},
				{"pos": 2, "name": "[l1] Team B", "score": 100, "members": [
					{"name": "l1-team-b", "score": 100}
				]}
			]
		}`))
	}))
	defer srv.Close()

	client := dashboards.NewCTFd(srv.URL)
	standings, err := client.Standings(context.Background())
	require.NoError(t, err)
	require.Len(t, standings, 2)

	require.Equal(t, 1, standings[0].Pos)
	require.Equal(t, "[l1] Team A", standings[0].Name)
	require.Equal(t, 300, standings[0].Score)
	require.Len(t, standings[0].Members, 1)
	require.Equal(t, "l1-team-a", standings[0].Members[0].Name)
}

func TestCTFdStandingsRejectsFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"success": false, "data": []}`))
	}))
	defer srv.Close()

	client := dashboards.NewCTFd(srv.URL)
	_, err := client.Standings(context.Background())
	require.Error(t, err)
}

func TestCTFdTeamSolvesParsesSolves(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/api/v1/teams/1/solves", r.URL.Path)
		_, _ = w.Write([]byte(`{
			"success": true,
			"data": [
				{"date": "2026-09-10T08:51:00Z", "challenge": {"value": 100}},
				{"date": "2026-09-10T09:10:00Z", "challenge": {"value": 150}}
			]
		}`))
	}))
	defer srv.Close()

	client := dashboards.NewCTFd(srv.URL)
	solves, err := client.TeamSolves(context.Background(), 1)
	require.NoError(t, err)
	require.Len(t, solves, 2)
	require.Equal(t, 100, solves[0].Value)
	require.Equal(t, 150, solves[1].Value)
	require.True(t, solves[1].Date.After(solves[0].Date), "solves must keep ascending order")
}

func TestPrometheusProbeSeriesFiltersByCampaignAndParses(t *testing.T) {
	var gotQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"status": "success",
			"data": {
				"resultType": "matrix",
				"result": [
					{
						"metric": {"service": "web-http", "node": "web", "topology": "cf-l1-team-a-8595aa47-g0"},
						"values": [[1789050900, "1"], [1789050930, "1"], [1789050960, "0"]]
					}
				]
			}
		}`))
	}))
	defer srv.Close()

	client := dashboards.NewPrometheus(srv.URL)
	start := time.Unix(1789050900, 0)
	end := time.Unix(1789050990, 0)
	series, err := client.ProbeSeries(context.Background(), "l1", start, end, 30*time.Second)
	require.NoError(t, err)

	// The campaign filter must land in the query.
	require.Contains(t, gotQuery.Get("query"), `topology=~"cf-l1-.*"`)
	require.Equal(t, "1789050900", gotQuery.Get("start"))
	require.Equal(t, "30s", gotQuery.Get("step"))

	require.Len(t, series, 1)
	require.Equal(t, "web-http", series[0].Service)
	require.Equal(t, "web", series[0].Node)
	require.Equal(t, "cf-l1-team-a-8595aa47-g0", series[0].Topology)
	require.Len(t, series[0].Samples, 3)
	require.Equal(t, []dashboards.Sample{
		{T: 1789050900, Up: true},
		{T: 1789050930, Up: true},
		{T: 1789050960, Up: false},
	}, series[0].Samples)
}

func TestPrometheusProbeSeriesWithoutCampaignQueriesAll(t *testing.T) {
	var gotQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.Query()
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"matrix","result":[]}}`))
	}))
	defer srv.Close()

	client := dashboards.NewPrometheus(srv.URL)
	_, err := client.ProbeSeries(context.Background(), "", time.Now(), time.Now(), 30*time.Second)
	require.NoError(t, err)
	require.False(t, strings.Contains(gotQuery.Get("query"), "topology"), "empty campaign must not add a topology filter")
}

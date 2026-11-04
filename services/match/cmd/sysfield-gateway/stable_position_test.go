package main

import (
	"encoding/json"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestStableGroupPreservesDuplicateOccurrencesAndCanonicalStreams(t *testing.T) {
	p := logPage{Status: "success"}
	p.Data.ResultType = "streams"
	p.Data.Result = []logStream{{Stream: map[string]string{"topology": "cf-a", "segment": "b"}, Values: [][]string{{"10", "same"}, {"10", "same"}}}, {Stream: map[string]string{"topology": "cf-a", "segment": "a"}, Values: [][]string{{"10", "other"}}}}
	records, digest, e := canonicalGroup(p, 10)
	require.NoError(t, e)
	require.Len(t, records, 3)
	require.Equal(t, "other", records[0].pair[1])
	p.Data.Result[0], p.Data.Result[1] = p.Data.Result[1], p.Data.Result[0]
	_, second, e := canonicalGroup(p, 10)
	require.NoError(t, e)
	require.Equal(t, digest, second)
	p.Data.Result[0].Values = append(p.Data.Result[0].Values, []string{"10", "new"})
	_, changed, e := canonicalGroup(p, 10)
	require.NoError(t, e)
	require.NotEqual(t, digest, changed)
}

func TestStablePositionChangedGroupReturnsConflict(t *testing.T) {
	topology, _ := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	values := [][]string{{"10", "same"}, {"10", "same"}, {"10", "last"}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		v := values
		if len(v) > limit {
			v = v[:limit]
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "streams", "result": []any{map[string]any{"stream": map[string]string{"topology": topology}, "values": v}}}})
	}))
	defer server.Close()
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team", ScenarioRevisionID: "rev-9"}}}, "http://unused", server.URL)
	request := func(path string) *httptest.ResponseRecorder {
		return doRequest(h, "GET", "/v1/assignments/asg-1/observations/stream?"+path, "campaign-1/team-a")
	}
	first := request("start=10&end=11&limit=1")
	require.Equal(t, 200, first.Code)
	var page logPage
	require.NoError(t, json.Unmarshal(first.Body.Bytes(), &page))
	cursor := page.Pagination.NextCursor
	second := request("cursor=" + cursor)
	require.Equal(t, 200, second.Code)
	values = append(values, []string{"10", "new"})
	changed := request("cursor=" + cursor)
	require.Equal(t, 409, changed.Code)
}

func TestThreeThousandSameTimestampRecordsPageWithoutLoss(t *testing.T) {
	topology, _ := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	values := make([][]string, 3000)
	for i := range values {
		values[i] = []string{"10", fmt.Sprintf(`{"sequence":%d,"padding":%q}`, i, strings.Repeat("x", 2000))}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		n = min(n, len(values))
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "streams", "result": []any{map[string]any{"stream": map[string]string{"topology": topology, "segment": "s"}, "values": values[:n]}}}})
	}))
	defer server.Close()
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team", ScenarioRevisionID: "rev-9"}}}, "http://unused", server.URL)
	query := "start=10&end=11&limit=200"
	seen := map[int]bool{}
	pages := 0
	for {
		r := doRequest(h, "GET", "/v1/assignments/asg-1/observations/stream?"+query, "campaign-1/team-a")
		require.Equal(t, 200, r.Code, r.Body.String())
		require.LessOrEqual(t, r.Body.Len(), pageBytes)
		var page logPage
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &page))
		for _, stream := range page.Data.Result {
			for _, pair := range stream.Values {
				var event struct {
					Sequence int `json:"sequence"`
				}
				require.NoError(t, json.Unmarshal([]byte(pair[1]), &event))
				require.False(t, seen[event.Sequence])
				seen[event.Sequence] = true
			}
		}
		pages++
		if !page.Pagination.HasMore {
			break
		}
		require.Less(t, pages, 30)
		query = "cursor=" + page.Pagination.NextCursor
	}
	require.Len(t, seen, 3000)
	require.Equal(t, 15, pages)
}

func TestCompletePrefixExcludesPartialTimestampBoundary(t *testing.T) {
	p := logPage{Status: "success"}
	p.Data.ResultType = "streams"
	p.Data.Result = []logStream{{Stream: map[string]string{"topology": "cf-a"}, Values: [][]string{{"10", "a"}, {"11", "b"}, {"11", "c"}}}}
	prefix, boundary, ok := completePrefix(p, 2)
	require.True(t, ok)
	require.Equal(t, int64(11), boundary)
	require.Equal(t, [][]string{{"10", "a"}}, prefix.Data.Result[0].Values)
}

func TestDistinctAndMixedTimestampPagesRemainEfficient(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		t.Run(fmt.Sprint(mixed), func(t *testing.T) {
			topology, _ := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
			values := make([][]string, 3000)
			for i := range values {
				stamp := i + 10
				if mixed && i >= 50 && i < 2550 {
					stamp = 60
				} else if mixed && i >= 2550 {
					stamp = i - 2490 + 10
				}
				values[i] = []string{strconv.Itoa(stamp), strconv.Itoa(i)}
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				n, _ := strconv.Atoi(r.URL.Query().Get("limit"))
				start, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
				end, _ := strconv.ParseInt(r.URL.Query().Get("end"), 10, 64)
				filtered := [][]string{}
				for _, v := range values {
					stamp, _ := strconv.ParseInt(v[0], 10, 64)
					if stamp >= start && stamp < end && len(filtered) < n {
						filtered = append(filtered, v)
					}
				}
				json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "streams", "result": []any{map[string]any{"stream": map[string]string{"topology": topology}, "values": filtered}}}})
			}))
			defer server.Close()
			h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team", ScenarioRevisionID: "rev-9"}}}, "http://unused", server.URL)
			query := "start=10&end=3010&limit=200"
			seen := map[string]bool{}
			pages := 0
			for {
				r := doRequest(h, "GET", "/v1/assignments/asg-1/observations/stream?"+query, "campaign-1/team-a")
				require.Equal(t, 200, r.Code, r.Body.String())
				var p logPage
				require.NoError(t, json.Unmarshal(r.Body.Bytes(), &p))
				for _, stream := range p.Data.Result {
					for _, pair := range stream.Values {
						require.False(t, seen[pair[1]], pair[1])
						seen[pair[1]] = true
					}
				}
				pages++
				require.Less(t, pages, 40)
				if !p.Pagination.HasMore {
					break
				}
				query = "cursor=" + p.Pagination.NextCursor
			}
			require.Len(t, seen, 3000)
		})
	}
}

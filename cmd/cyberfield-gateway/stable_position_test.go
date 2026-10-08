package main

import (
	"encoding/json"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/app/assignmentquery"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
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
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", ScenarioRevisionID: "rev-9"}}}, "http://unused", server.URL)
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
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", ScenarioRevisionID: "rev-9"}}}, "http://unused", server.URL)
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

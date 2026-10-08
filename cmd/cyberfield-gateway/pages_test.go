package main

import (
	"encoding/json"
	"github.com/pku-asal/cyberfield/internal/app/assignmentquery"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestPageRejectsMalformedSuccess(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`{"status":"success"}`)) }))
	defer s.Close()
	_, _, e := fetchObservationPage(t.Context(), s.Client(), s.URL, "cf-test", "", 1, 2, 10)
	require.Error(t, e)
}
func TestCursorBindsAuthorizationScope(t *testing.T) {
	key := []byte("test key")
	p := pageCursor{Assignment: "a", Topology: "cf-a", EventType: "process_exec", Next: 1, End: 5, Limit: 10}
	token := encodeCursor(key, p)
	got, e := decodeCursor(key, token)
	require.NoError(t, e)
	require.Equal(t, p, got)
	_, e = decodeCursor([]byte("different"), token)
	require.Error(t, e)
	var v map[string]any
	require.NoError(t, json.Unmarshal([]byte(`{}`), &v))
}

func TestWindowPagesNeverSplitEqualTimestampGroup(t *testing.T) {
	topology, _ := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	calls := 0
	loki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		start, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
		end, _ := strconv.ParseInt(r.URL.Query().Get("end"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		values := [][]string{}
		for _, v := range [][]string{{"10", "a"}, {"10", "b"}, {"11", "c"}} {
			n, _ := strconv.ParseInt(v[0], 10, 64)
			if n >= start && n <= end && len(values) < limit {
				values = append(values, v)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "streams", "result": []any{map[string]any{"stream": map[string]string{"topology": topology}, "values": values}}}})
	}))
	defer loki.Close()
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", ScenarioRevisionID: "rev-9"}}}, "http://unused", loki.URL)
	path := "/v1/assignments/asg-1/observations/stream?start=10&end=11&limit=2"
	r := doRequest(h, "GET", path, "campaign-1/team-a")
	require.Equal(t, 200, r.Code)
	var p logPage
	require.NoError(t, json.Unmarshal(r.Body.Bytes(), &p))
	require.Len(t, p.Data.Result[0].Values, 2)
	require.True(t, p.Pagination.HasMore)
	before := calls
	denied := doRequest(h, "GET", "/v1/assignments/asg-1/observations/stream?cursor="+p.Pagination.NextCursor, "campaign-1/team-b")
	require.Equal(t, 403, denied.Code)
	require.Equal(t, before, calls)
	r = doRequest(h, "GET", "/v1/assignments/asg-1/observations/stream?cursor="+p.Pagination.NextCursor, "campaign-1/team-a")
	require.Equal(t, 200, r.Code)
	require.NoError(t, json.Unmarshal(r.Body.Bytes(), &p))
	require.Equal(t, [][]string{{"11", "c"}}, p.Data.Result[0].Values)
	require.False(t, p.Pagination.HasMore)
}

func TestPageBudgetsRejectOversizeAndForeignStreams(t *testing.T) {
	for _, body := range []string{strings.Repeat("x", pageBytes+1), `{"status":"success","data":{"resultType":"streams","result":[{"stream":{"topology":"foreign"},"values":[]}]}}`} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		_, _, e := fetchObservationPage(t.Context(), s.Client(), s.URL, "cf-test", "", 1, 2, 10)
		require.Error(t, e)
		s.Close()
	}
	_, e := decodeCursor([]byte("key"), strings.Repeat("A", 2049))
	require.Error(t, e)
}
func TestSameTimestampOverflowFailsExplicitlyWithoutCursor(t *testing.T) {
	topology, _ := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "streams", "result": []any{map[string]any{"stream": map[string]string{"topology": topology}, "values": [][]string{{"10", "a"}, {"10", "b"}}}}}})
	}))
	defer s.Close()
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", ScenarioRevisionID: "rev-9"}}}, "http://unused", s.URL)
	r := doRequest(h, "GET", "/v1/assignments/asg-1/observations/stream?start=10&end=10&limit=1", "campaign-1/team-a")
	require.Equal(t, 422, r.Code)
	require.NotContains(t, r.Body.String(), "next_cursor")
}

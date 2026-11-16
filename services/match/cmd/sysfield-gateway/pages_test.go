package main

import (
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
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
			if n >= start && n < end && len(values) < limit {
				values = append(values, v)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "streams", "result": []any{map[string]any{"stream": map[string]string{"topology": topology}, "values": values}}}})
	}))
	defer loki.Close()
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team", ScenarioRevisionID: "rev-9"}}}, "http://unused", loki.URL)
	path := "/v1/assignments/asg-1/observations/stream?start=10&end=12&limit=2"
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
func TestSameTimestampOverflowReturnsStablePositionCursor(t *testing.T) {
	topology, _ := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "streams", "result": []any{map[string]any{"stream": map[string]string{"topology": topology}, "values": [][]string{{"10", "a"}, {"10", "b"}}}}}})
	}))
	defer s.Close()
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team", ScenarioRevisionID: "rev-9"}}}, "http://unused", s.URL)
	r := doRequest(h, "GET", "/v1/assignments/asg-1/observations/stream?start=10&end=11&limit=1", "campaign-1/team-a")
	require.Equal(t, 200, r.Code)
	require.Contains(t, r.Body.String(), "next_cursor")
}

func TestInvalidPageParametersNeverReachUpstream(t *testing.T) {
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; t.Error("invalid parameters reached Loki") }))
	defer s.Close()
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team", ScenarioRevisionID: "rev-9"}}}, "http://unused", s.URL)
	for _, query := range []string{"start=10&end=10", "start=11&end=10", "start=bad&end=12", "start=-1&end=12", "start=0&end=86400000000001", "limit=201", "limit=0", "cursor=tampered", "start=9223372036854775808"} {
		r := doRequest(h, "GET", "/v1/assignments/asg-1/observations/stream?"+query, "campaign-1/team-a")
		require.Equal(t, 400, r.Code, query)
	}
	require.Zero(t, calls)
}

// A burst after a long quiet period must be reachable within the client's
// bounded empty-page budget (apps/match readStream skips at most 60 empty
// pages) and an empty minute must never cause records to be skipped.
func TestEmptyWindowsAdvanceToNextRecordWithoutSkipping(t *testing.T) {
	topology, _ := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	minute := int64(60_000_000_000)
	base := int64(1_000_000_000_000)
	quiet := base + 3*60*minute
	var values [][]string
	for i := range 5 {
		values = append(values, []string{strconv.FormatInt(base+int64(i)*minute, 10), "early-" + strconv.Itoa(i)})
	}
	values = append(values,
		[]string{strconv.FormatInt(quiet, 10), "after-quiet"},
		[]string{strconv.FormatInt(quiet+30_000_000_000, 10), "same-minute"},
		[]string{strconv.FormatInt(quiet+2*minute, 10), "two-minutes-later"},
		[]string{strconv.FormatInt(quiet+9*minute, 10), "nine-minutes-later"},
	)
	loki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start, _ := strconv.ParseInt(r.URL.Query().Get("start"), 10, 64)
		end, _ := strconv.ParseInt(r.URL.Query().Get("end"), 10, 64)
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		matched := [][]string{}
		for _, v := range values {
			n, _ := strconv.ParseInt(v[0], 10, 64)
			if n >= start && n < end && len(matched) < limit {
				matched = append(matched, v)
			}
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "streams", "result": []any{map[string]any{"stream": map[string]string{"topology": topology}, "values": matched}}}})
	}))
	defer loki.Close()
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team", ScenarioRevisionID: "rev-9"}}}, "http://unused", loki.URL)
	query := "start=" + strconv.FormatInt(base, 10) + "&end=" + strconv.FormatInt(base+24*60*minute, 10) + "&limit=200"
	seen := []string{}
	pages, emptyRun, maxEmptyRun := 0, 0, 0
	for {
		r := doRequest(h, "GET", "/v1/assignments/asg-1/observations/stream?"+query, "campaign-1/team-a")
		require.Equal(t, 200, r.Code, r.Body.String())
		var p logPage
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &p))
		count := 0
		for _, stream := range p.Data.Result {
			for _, pair := range stream.Values {
				seen = append(seen, pair[1])
				count++
			}
		}
		if count == 0 {
			emptyRun++
			maxEmptyRun = max(maxEmptyRun, emptyRun)
		} else {
			emptyRun = 0
		}
		pages++
		require.Less(t, pages, 200, "bounded traversal")
		if !p.Pagination.HasMore {
			break
		}
		query = "cursor=" + p.Pagination.NextCursor
	}
	require.Equal(t, []string{"early-0", "early-1", "early-2", "early-3", "early-4", "after-quiet", "same-minute", "two-minutes-later", "nine-minutes-later"}, seen)
	require.LessOrEqual(t, maxEmptyRun, 1, "an empty page must jump to the next record")
}

func TestEmptyWindowProbeFailureIsNotReportedAsEmpty(t *testing.T) {
	topology, _ := campaign.DeriveTopologyName("campaign-1", "team-a", "rev-9", 0)
	loki := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// The first minute is empty; Loki then fails while the rest of the
		// range is probed for the next record.
		if r.URL.Query().Get("start") == "0" {
			json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "streams", "result": []any{map[string]any{"stream": map[string]string{"topology": topology}, "values": [][]string{}}}}})
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer loki.Close()
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team", ScenarioRevisionID: "rev-9"}}}, "http://unused", loki.URL)
	r := doRequest(h, "GET", "/v1/assignments/asg-1/observations/stream?start=0&end=600000000000&limit=1", "campaign-1/team-a")
	require.Equal(t, 502, r.Code, r.Body.String())
}

func TestCursorScopeChangeRejectedBeforeLoki(t *testing.T) {
	h := &handler{cursorKey: []byte("test key")}
	token := encodeCursor(h.cursorKey, pageCursor{Assignment: "a", Topology: "cf-own", EventType: "process_exec", Next: 1, End: 3, Limit: 10})
	for _, query := range []string{"cursor=" + token + "&event_type=process_exit", "cursor=" + token + "&event_type=process_exec&start=1"} {
		request := httptest.NewRequest("GET", "/v1/assignments/a/observations/stream?"+query, nil)
		request.SetPathValue("assignment_id", "a")
		w := httptest.NewRecorder()
		h.serveObservationPage(w, request, "cf-own")
		require.Equal(t, 400, w.Code)
	}
	request := httptest.NewRequest("GET", "/?cursor="+token+"&event_type=process_exec", nil)
	request.SetPathValue("assignment_id", "other")
	w := httptest.NewRecorder()
	h.serveObservationPage(w, request, "cf-own")
	require.Equal(t, 400, w.Code)
}

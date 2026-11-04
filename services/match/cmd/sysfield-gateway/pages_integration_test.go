package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/assignmentquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// The caller owns an isolated Loki seeded with 3000 JSON lines containing
// sequence 0..2999 and padding of >=2000 bytes. Consecutive pairs should share
// a timestamp. This test only queries it; it never mutates or starts services.
func TestRealLokiGatewayPagination(t *testing.T) {
	endpoint := os.Getenv("CF_TEST_LOKI_URL")
	if endpoint == "" {
		t.Skip("explicit disposable Loki endpoint required")
	}
	start, end := os.Getenv("CF_TEST_LOKI_START"), os.Getenv("CF_TEST_LOKI_END")
	for _, value := range []string{start, end} {
		_, err := strconv.ParseInt(value, 10, 64)
		require.NoError(t, err, "explicit half-open range required")
	}
	h := newTestHandler(t, fakeReader{assignment: assignmentquery.Assignment{Assignment: campaign.Assignment{CampaignID: "campaign-1", TeamID: "team-a", BlueTeamID: "team-a", RedTeamID: "red-team", ScenarioRevisionID: "rev-9"}}}, "http://unused", endpoint)
	query := url.Values{"start": {start}, "end": {end}, "limit": {"200"}, "event_type": {"process_exec"}}
	seen := map[int]bool{}
	pages := 0
	began := time.Now()
	for {
		require.Less(t, pages, 512, "bounded traversal")
		r := doRequest(h, http.MethodGet, "/v1/assignments/asg-1/observations/stream?"+query.Encode(), "campaign-1/team-a")
		require.Equal(t, 200, r.Code, r.Body.String())
		require.LessOrEqual(t, r.Body.Len(), pageBytes+4096)
		var page logPage
		require.NoError(t, json.Unmarshal(r.Body.Bytes(), &page))
		require.NotNil(t, page.Pagination)
		count := 0
		for _, stream := range page.Data.Result {
			for _, pair := range stream.Values {
				var event struct {
					Sequence int    `json:"sequence"`
					Padding  string `json:"padding"`
				}
				require.NoError(t, json.Unmarshal([]byte(pair[1]), &event))
				require.GreaterOrEqual(t, event.Sequence, 0)
				require.Less(t, event.Sequence, 3000)
				require.GreaterOrEqual(t, len(event.Padding), 2000)
				require.False(t, seen[event.Sequence], "duplicate sequence %d", event.Sequence)
				seen[event.Sequence] = true
				count++
			}
		}
		require.LessOrEqual(t, count, 200)
		pages++
		if !page.Pagination.HasMore {
			break
		}
		require.NotEmpty(t, page.Pagination.NextCursor)
		query = url.Values{"cursor": {page.Pagination.NextCursor}, "event_type": {"process_exec"}}
	}
	require.Len(t, seen, 3000)
	t.Logf("real gateway: %d unique records, %d pages, %s", len(seen), pages, time.Since(began))
}

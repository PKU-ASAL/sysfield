package sysbox

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func capacityServer(t *testing.T, status int, body string) (*Client, *http.Request) {
	t.Helper()
	var seen http.Request
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = *r.Clone(r.Context())
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	client, err := NewClientWithToken(server.URL, "worker-token")
	require.NoError(t, err)
	_ = seen
	return client, &seen
}

func TestTheCapacityReadingIsTheRuntimesRemainingAndTotalAskedForTheAgentWithItsToken(t *testing.T) {
	client, seen := capacityServer(t, 200, `{"agent_id":"worker-a","total":{"cpu_millis":8000,"memory_bytes":8589934592,"disk_bytes":1},
	 "used":{"cpu_millis":2000,"memory_bytes":1073741824},"remaining":{"cpu_millis":6000,"memory_bytes":7516192768},"topologies":2}`)
	room, err := client.Capacity(context.Background(), "worker-a")
	require.NoError(t, err)
	require.Equal(t, int64(6000), room.CPUMillis)
	require.Equal(t, int64(8000), room.TotalCPUMillis)
	require.Equal(t, int64(7516192768), room.MemoryBytes)
	require.Equal(t, int64(8589934592), room.TotalMemoryBytes)
	require.Equal(t, "/v1/agents/worker-a/capacity", seen.URL.Path)
	require.Equal(t, "Bearer worker-token", seen.Header.Get("Authorization"))
}

func TestEveryWayTheRuntimeCannotSayIsUnknownNotAnError(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"an older runtime without the route": {404, `{"error":"not found"}`},
		"no fresh inventory":                 {409, `{"error":"inventory_stale: agent worker-a"}`},
		"a server error":                     {500, `boom`},
		"not json":                           {200, `<html>`},
		"no totals":                          {200, `{"total":{"cpu_millis":0,"memory_bytes":0},"remaining":{"cpu_millis":5,"memory_bytes":5}}`},
	} {
		client, _ := capacityServer(t, tc.status, tc.body)
		_, err := client.Capacity(context.Background(), "worker-a")
		require.ErrorIs(t, err, ErrRoomUnknown, name)
	}
	client, err := NewClientWithToken("http://127.0.0.1:1", "t")
	require.NoError(t, err)
	_, err = client.Capacity(context.Background(), "worker-a")
	require.ErrorIs(t, err, ErrRoomUnknown, "an unreachable runtime")
}

func TestARuntimeThatIsFullReportsZeroRemainingAndStaysAReading(t *testing.T) {
	client, _ := capacityServer(t, 200, `{"total":{"cpu_millis":8000,"memory_bytes":8000},"remaining":{"cpu_millis":0,"memory_bytes":0}}`)
	room, err := client.Capacity(context.Background(), "worker-a")
	require.NoError(t, err)
	require.True(t, room.None())
}

package sysbox

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

func placementHandler(body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
}

// The placement projection is Sysbox's contract, so its version and protocol
// are checked here; the access flow receives only a placement it can use.
func TestGetPlacementAcceptsOnlyTheProjectionThisAdapterUnderstands(t *testing.T) {
	const good = `{"schema_version":1,"topology":"cf-x-g0","agent_id":"host-1","protocol":"agent.v1","bound_at":"2026-11-18T00:00:00Z"}`
	placement, err := newTestClient(t, placementHandler(good), 0).GetPlacement(context.Background(), "cf-x-g0")
	require.NoError(t, err)
	require.Equal(t, "host-1", placement.Worker)
	require.Equal(t, "agent.v1", placement.Protocol)
	require.False(t, placement.BoundAt.IsZero())

	for name, body := range map[string]string{
		"another schema version": `{"schema_version":2,"topology":"cf-x-g0","agent_id":"host-1","protocol":"agent.v1","bound_at":"2026-11-18T00:00:00Z"}`,
		"another protocol":       `{"schema_version":1,"topology":"cf-x-g0","agent_id":"host-1","protocol":"agent.v2","bound_at":"2026-11-18T00:00:00Z"}`,
		"no protocol":            `{"schema_version":1,"topology":"cf-x-g0","agent_id":"host-1","bound_at":"2026-11-18T00:00:00Z"}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := newTestClient(t, placementHandler(body), 0).GetPlacement(context.Background(), "cf-x-g0")
			require.ErrorContains(t, err, "unsupported placement projection")
		})
	}
}

package tetragon

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNormalizeTetragonEvent(t *testing.T) {
	raw := []byte(`{"timestamp":"2026-08-21T12:00:00Z","session_id":"sensor-session-a","sandbox_id":"sandbox-a","generation":7,"node_id":"web","process":{"pid":2211,"comm":"curl","binary":"/usr/bin/curl"},"syscall":{"name":"execve","args":["/usr/bin/curl","-s","http://10.0.0.1"],"return":0,"outcome":"allow"}}`)

	event, err := NormalizeTetragonEvent(raw)

	require.NoError(t, err)
	require.Equal(t, "sensor-session-a", event.SessionID)
	require.Equal(t, "sandbox-a", event.SandboxID)
	require.Equal(t, int64(7), event.Generation)
	require.Equal(t, "web", event.NodeID)
	require.Equal(t, 2211, event.PID)
	require.Equal(t, "curl", event.Process)
	require.Equal(t, "execve", event.Syscall)
	require.Equal(t, "allow", event.Outcome)
	require.Equal(t, time.Date(2026, time.August, 21, 12, 0, 0, 0, time.UTC), event.Timestamp)
	require.Equal(t, []string{"/usr/bin/curl", "-s", "http://10.0.0.1"}, event.Arguments)
}

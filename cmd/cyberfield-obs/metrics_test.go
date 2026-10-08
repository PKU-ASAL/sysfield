package main

import (
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestConsumerNeverInventsHealthyCapture(t *testing.T) {
	sensor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "unavailable", 503) }))
	defer sensor.Close()
	result := httptest.NewRecorder()
	sourceMetrics(sensor.URL).ServeHTTP(result, httptest.NewRequest("GET", "/metrics", nil))
	require.Contains(t, result.Body.String(), "capture_available 0")
}
func TestConsumerForwardsAuthoritativeSensorCaptureHealth(t *testing.T) {
	sensor := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("cyberfield_observation_capture_available 1\n"))
	}))
	defer sensor.Close()
	result := httptest.NewRecorder()
	sourceMetrics(sensor.URL).ServeHTTP(result, httptest.NewRequest("GET", "/metrics", nil))
	require.Contains(t, result.Body.String(), "capture_available 1")
}

func TestReplayMetricsReportsBacklogAndErrors(t *testing.T) {
	r := newReplay(t.TempDir(), "http://loki")
	r.pendingFiles.Store(2)
	r.pendingBytes.Store(4096)
	r.lastSuccessUnix.Store(123)
	r.errors.Store(3)
	result := httptest.NewRecorder()
	replayMetrics(r).ServeHTTP(result, httptest.NewRequest("GET", "/replay-metrics", nil))
	body := result.Body.String()
	require.Contains(t, body, "cyberfield_observation_replay_pending_files 2")
	require.Contains(t, body, "cyberfield_observation_replay_pending_bytes 4096")
	require.Contains(t, body, "cyberfield_observation_replay_last_success_timestamp_seconds 123")
	require.Contains(t, body, "cyberfield_observation_replay_errors_total 3")
}

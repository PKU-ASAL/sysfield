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

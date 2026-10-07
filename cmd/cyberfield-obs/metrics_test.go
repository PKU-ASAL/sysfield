package main

import (
	"github.com/stretchr/testify/require"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCaptureMetricsUnavailableBeforeStartAndAfterEOF(t *testing.T) {
	r := newRouter(t.TempDir())
	read := func() string {
		w := httptest.NewRecorder()
		r.metrics(w, httptest.NewRequest("GET", "/metrics", nil))
		return w.Body.String()
	}
	require.Contains(t, read(), "cyberfield_observation_capture_available 0")
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- r.run(pr) }()
	require.Eventually(t, func() bool { return strings.Contains(read(), "cyberfield_observation_capture_available 1") }, 1000000000, 1000000)
	require.NoError(t, pw.Close())
	require.NoError(t, <-done)
	require.Contains(t, read(), "cyberfield_observation_capture_available 0")
}

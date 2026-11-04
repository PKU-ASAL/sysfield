package main

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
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
		_, _ = w.Write([]byte("sysfield_observation_capture_available 1\n"))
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
	require.Contains(t, body, "sysfield_observation_replay_pending_files 2")
	require.Contains(t, body, "sysfield_observation_replay_pending_bytes 4096")
	require.Contains(t, body, "sysfield_observation_replay_last_success_timestamp_seconds 123")
	require.Contains(t, body, "sysfield_observation_replay_errors_total 3")
}

func TestPendingUsesCommittedWatermarkAndRejectsInvalidCursor(t *testing.T) {
	base := t.TempDir()
	writer := observationarchive.NewWriter(base, 1024, 1)
	defer writer.Close()
	require.NoError(t, writer.Append("cf-test", `{}`))
	m, e := observationarchive.Load(base, "cf-test")
	require.NoError(t, e)
	segment := m.Segments[0]
	path := filepath.Join(base, "observations", "cf-test", segment.File)
	f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0600)
	require.NoError(t, e)
	_, e = f.WriteString("uncommitted")
	require.NoError(t, e)
	require.NoError(t, f.Close())
	r := newReplay(base, "unused")
	require.NoError(t, r.refreshPending())
	require.Equal(t, segment.Bytes, r.pendingBytes.Load())
	since := r.pendingSinceUnix.Load()
	require.Positive(t, since)
	require.NoError(t, r.refreshPending())
	require.Equal(t, since, r.pendingSinceUnix.Load())
	require.NoError(t, os.WriteFile(path+".loki-offset", []byte("-1"), 0600))
	require.Error(t, r.refreshPending())
	require.Equal(t, segment.Bytes, r.pendingBytes.Load())
	require.False(t, r.scanAvailable.Load())
}

func TestPartialSuccessfulPassDoesNotDeclareBacklogCleared(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "observations", "cf-test")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, writeReplayFixture(filepath.Join(dir, "events-00000000000000000001.jsonl"), []byte(strings.Repeat("{}\n", 6000)), 0600))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer server.Close()
	r := newReplay(base, server.URL)
	require.NoError(t, r.refreshPending())
	since := r.pendingSinceUnix.Load()
	require.NoError(t, r.pass())
	require.Positive(t, r.pendingBytes.Load())
	require.Equal(t, since, r.pendingSinceUnix.Load())
	require.Positive(t, r.lastSuccessUnix.Load())
	require.NoError(t, r.pass())
	require.NoError(t, r.pass())
	require.Zero(t, r.pendingSinceUnix.Load())
	last := r.lastSuccessUnix.Load()
	require.NoError(t, r.pass())
	require.Equal(t, last, r.lastSuccessUnix.Load())
}

func TestLokiFailureDoesNotInvalidateAuthoritativeBacklog(t *testing.T) {
	base := t.TempDir()
	writer := observationarchive.NewWriter(base, 1024, 1)
	defer writer.Close()
	require.NoError(t, writer.Append("cf-test", `{}`))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) }))
	defer server.Close()
	r := newReplay(base, server.URL)
	require.Error(t, r.pass())
	require.Positive(t, r.pendingBytes.Load())
	require.True(t, r.scanAvailable.Load())
	require.Positive(t, r.errors.Load())
}
func TestManifestMissingSegmentCannotPublishEmptyBacklog(t *testing.T) {
	base := t.TempDir()
	writer := observationarchive.NewWriter(base, 1024, 1)
	require.NoError(t, writer.Append("cf-test", `{}`))
	require.NoError(t, writer.Close())
	m, e := observationarchive.Load(base, "cf-test")
	require.NoError(t, e)
	r := newReplay(base, "unused")
	require.NoError(t, r.refreshPending())
	previous := r.pendingBytes.Load()
	require.NoError(t, os.Remove(filepath.Join(base, "observations", "cf-test", m.Segments[0].File)))
	require.Error(t, r.refreshPending())
	require.False(t, r.scanAvailable.Load())
	require.Equal(t, previous, r.pendingBytes.Load())
	require.NoError(t, os.WriteFile(filepath.Join(base, "observations", "cf-test", "manifest.json"), []byte("bad"), 0600))
	require.Error(t, r.refreshPending())
	require.False(t, r.scanAvailable.Load())
}

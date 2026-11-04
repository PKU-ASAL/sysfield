package observationsource

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"github.com/stretchr/testify/require"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSourcePersistsWhileNoConsumerExistsAndReplayIDsRemainStable(t *testing.T) {
	root := t.TempDir()
	source, err := New(Config{Base: root, SegmentBytes: 1 << 20, TotalBytes: 1 << 20, MaxOpen: 4, ObserverReady: func() bool { return true }})
	require.NoError(t, err)
	source.router.cache[strings.Repeat("a", 64)] = "cf-test"
	reader, writer := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- source.Run(reader) }()
	source.SetSubscribed(true)
	line := `{"process_exec":{"process":{"docker":"` + strings.Repeat("a", 64) + `","binary":"collector-was-down"}}}`
	_, err = io.WriteString(writer, line+"\n")
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		manifest, e := observationarchive.Load(root, "cf-test")
		return e == nil && len(manifest.Segments) > 0
	}, time.Second, 10*time.Millisecond)
	_ = writer.Close()
	require.NoError(t, <-done)
	manifest, err := observationarchive.Load(root, "cf-test")
	require.NoError(t, err)
	before, err := observationarchive.Read(root, "cf-test", manifest.Segments[0], 0, 1<<20)
	require.NoError(t, err)
	after, err := observationarchive.Read(root, "cf-test", manifest.Segments[0], 0, 1<<20)
	require.NoError(t, err)
	require.Equal(t, before, after)
	require.Len(t, after, 1)
}
func TestSourceDoesNotReportReadyBeforeInternalSubscription(t *testing.T) {
	source, err := New(Config{Base: t.TempDir(), SegmentBytes: 1 << 20, TotalBytes: 1 << 20, MaxOpen: 4, ObserverReady: func() bool { return true }})
	require.NoError(t, err)
	source.router.capturing.Store(true)
	response := httptest.NewRecorder()
	source.Metrics(response, httptest.NewRequest("GET", "/metrics", nil))
	require.Contains(t, response.Body.String(), "capture_available 0")
	source.SetSubscribed(true)
	require.NoError(t, source.Ready(t.Context()))
	require.True(t, source.router.capturing.Load(), "diagnostic read never mutates capture state")
}

func TestSubscribedSourceStillRequiresActualSensorReadiness(t *testing.T) {
	ready := false
	source, err := New(Config{Base: t.TempDir(), SegmentBytes: 1 << 20, TotalBytes: 1 << 20, MaxOpen: 4, ObserverReady: func() bool { return ready }})
	require.NoError(t, err)
	source.router.capturing.Store(true)
	source.SetSubscribed(true)
	for _, sensorReady := range []bool{false, true, false} {
		ready = sensorReady
		response := httptest.NewRecorder()
		source.Metrics(response, httptest.NewRequest("GET", "/metrics", nil))
		if sensorReady {
			require.NoError(t, source.Ready(t.Context()))
			require.Contains(t, response.Body.String(), "capture_available 1")
		} else {
			require.Error(t, source.Ready(t.Context()))
			require.Contains(t, response.Body.String(), "capture_available 0")
		}
	}
}

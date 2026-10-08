package main

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Sensor health cannot be inferred from this consumer process being alive.
func sourceMetrics(endpoint string) http.Handler {
	client := &http.Client{Timeout: 2 * time.Second}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, strings.TrimRight(endpoint, "/")+"/metrics", nil)
		if err != nil {
			fmt.Fprintln(w, "cyberfield_observation_capture_available 0")
			return
		}
		response, err := client.Do(req)
		if err != nil {
			fmt.Fprintln(w, "cyberfield_observation_capture_available 0")
			return
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			fmt.Fprintln(w, "cyberfield_observation_capture_available 0")
			return
		}
		body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		if err != nil {
			fmt.Fprintln(w, "cyberfield_observation_capture_available 0")
			return
		}
		_, _ = w.Write(body)
	})
}

func replayMetrics(r *replay) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		available := 0
		if r.scanAvailable.Load() {
			available = 1
		}
		fmt.Fprintf(w, "cyberfield_observation_replay_diagnostics_available %d\ncyberfield_observation_replay_pending_since_timestamp_seconds %d\ncyberfield_observation_replay_last_scan_timestamp_seconds %d\n", available, r.pendingSinceUnix.Load(), r.lastScanUnix.Load())
		fmt.Fprintf(w, "# TYPE cyberfield_observation_replay_pending_files gauge\ncyberfield_observation_replay_pending_files %d\n", r.pendingFiles.Load())
		fmt.Fprintf(w, "# TYPE cyberfield_observation_replay_pending_bytes gauge\ncyberfield_observation_replay_pending_bytes %d\n", r.pendingBytes.Load())
		fmt.Fprintf(w, "# TYPE cyberfield_observation_replay_last_success_timestamp_seconds gauge\ncyberfield_observation_replay_last_success_timestamp_seconds %d\n", r.lastSuccessUnix.Load())
		fmt.Fprintf(w, "# TYPE cyberfield_observation_replay_errors_total counter\ncyberfield_observation_replay_errors_total %d\n", r.errors.Load())
	})
}

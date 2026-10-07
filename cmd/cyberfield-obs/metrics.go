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

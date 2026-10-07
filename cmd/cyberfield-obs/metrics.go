package main

import (
	"fmt"
	"net/http"
)

// Availability means the source reader is running, not that the sensor has
// never lost an event. EOF, capture failure and process death invalidate it.
func (r *router) metrics(w http.ResponseWriter, _ *http.Request) {
	available := 0
	if r.capturing.Load() {
		available = 1
	}
	r.mu.Lock()
	used, limit := int64(0), r.totalBytes
	if r.archive != nil {
		used, limit = r.archive.Usage()
	}
	r.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintf(w, "# TYPE cyberfield_observation_capture_available gauge\ncyberfield_observation_capture_available %d\n# TYPE cyberfield_observation_archive_bytes gauge\ncyberfield_observation_archive_bytes %d\n# TYPE cyberfield_observation_archive_quota_bytes gauge\ncyberfield_observation_archive_quota_bytes %d\n", available, used, limit)
}

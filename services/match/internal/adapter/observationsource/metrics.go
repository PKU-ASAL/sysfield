package observationsource

import (
	"fmt"
	"net/http"
)

// Availability means the source reader is running, not that the sensor has
// never lost an event. EOF, capture failure and process death invalidate it.
func (r *router) metrics(w http.ResponseWriter, req *http.Request) { r.metricsReady(w, req, true) }
func (r *router) metricsReady(w http.ResponseWriter, req *http.Request, subscribed bool) {
	r.metricsReadyUsage(w, req, subscribed, 0)
}
func (r *router) metricsReadyUsage(w http.ResponseWriter, _ *http.Request, subscribed bool, initialUsed int64) {
	available := 0
	if r.capturing.Load() && subscribed && !r.lookupFailed.Load() {
		available = 1
	}
	r.mu.Lock()
	used, limit := initialUsed, r.totalBytes
	if r.archive != nil {
		current, quota := r.archive.Usage()
		used, limit = max(used, current), quota
	}
	r.mu.Unlock()
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	fmt.Fprintf(w, "# TYPE cyberfield_observation_capture_available gauge\ncyberfield_observation_capture_available %d\n# TYPE cyberfield_observation_archive_bytes gauge\ncyberfield_observation_archive_bytes %d\n# TYPE cyberfield_observation_archive_quota_bytes gauge\ncyberfield_observation_archive_quota_bytes %d\n", available, used, limit)
	fmt.Fprintf(w, "# TYPE cyberfield_observation_committed_events_total counter\ncyberfield_observation_committed_events_total %d\n# TYPE cyberfield_observation_last_commit_lag_seconds gauge\ncyberfield_observation_last_commit_lag_seconds %g\n", r.committed.Load(), float64(r.lagNanos.Load())/1e9)
	fmt.Fprintf(w, "# TYPE cyberfield_observation_source_lookup_failures_total counter\ncyberfield_observation_source_lookup_failures_total %d\n", r.unresolved.Load())
}

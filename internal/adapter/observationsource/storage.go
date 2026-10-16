package observationsource

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/adapter/observationarchive"
	"net/http"
	"time"
)

type captureFailure struct{ reason string }
type HealthSnapshot struct {
	Ready    bool                                 `json:"ready"`
	Reason   string                               `json:"reason,omitempty"`
	Capacity *observationarchive.CapacitySnapshot `json:"capacity,omitempty"`
}

func (s *Source) setStorageFailure(err error) {
	s.failure.CompareAndSwap(nil, &captureFailure{reason: observationarchive.FailureReason(err)})
}
func (s *Source) HealthSnapshot() HealthSnapshot {
	out := HealthSnapshot{Ready: s.sensorReady() && s.subscribed.Load() && s.router.capturing.Load() && !s.router.lookupFailed.Load(), Capacity: s.capacity.Load()}
	if !out.Ready {
		out.Reason = "source_unready"
	}
	if out.Capacity != nil {
		copy := *out.Capacity
		if copy.TimeToFullSeconds != nil {
			eta := *copy.TimeToFullSeconds
			copy.TimeToFullSeconds = &eta
		}
		out.Capacity = &copy
		if out.Ready {
			out.Reason = copy.Reason
		}
		if time.Since(copy.CheckedAt) > 15*time.Second {
			out.Ready = false
			out.Reason = "archive_capacity_stale"
		}
	}
	if failure := s.failure.Load(); failure != nil {
		out.Ready = false
		out.Reason = failure.reason
	}
	return out
}
func (s *Source) Health(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	out := s.HealthSnapshot()
	if !out.Ready {
		w.WriteHeader(503)
	}
	_ = json.NewEncoder(w).Encode(out)
}

// MonitorStorage is a background task in the sensor, never an event callback.
// It returns on unsafe storage so the sensor owner can cancel capture.
func (s *Source) MonitorStorage(ctx context.Context) error {
	if s.storage == nil {
		return fmt.Errorf("source storage monitor is not configured")
	}
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
		if err := s.sampleStorage(); err != nil {
			s.setStorageFailure(err)
			return err
		}
	}
}
func (s *Source) sampleStorage() error {
	next, err := s.storage.Sample()
	previous := s.capacity.Load()
	used := s.initialUsed
	s.router.mu.Lock()
	if s.router.archive != nil {
		current, _ := s.router.archive.Usage()
		used = max(used, current)
	}
	s.router.mu.Unlock()
	prior := observationarchive.CapacitySnapshot{}
	if previous != nil {
		prior = *previous
	}
	next = observationarchive.WithUsage(next, prior, used, s.router.totalBytes, s.storage.MinFreeBytes)
	s.capacity.Store(&next)
	if err != nil {
		return err
	}
	if next.Reason == observationarchive.QuotaExhausted {
		return observationarchive.ErrArchiveQuota
	}
	return nil
}
func (s *Source) storageMetrics(w http.ResponseWriter) {
	health := s.HealthSnapshot()
	reason := health.Reason
	if reason == "" {
		reason = "healthy"
	}
	fmt.Fprintf(w, "cyberfield_observation_storage_status{reason=%q} 1\n", reason)
	if c := health.Capacity; c != nil {
		fmt.Fprintf(w, "cyberfield_observation_filesystem_bytes %d\ncyberfield_observation_filesystem_free_bytes %d\ncyberfield_observation_filesystem_available_bytes %d\ncyberfield_observation_capacity_checked_timestamp_seconds %d\ncyberfield_observation_archive_growth_bytes_per_second %g\n", c.TotalBytes, c.FreeBytes, c.AvailableBytes, c.CheckedAt.Unix(), c.GrowthBytesPerSecond)
		if c.TimeToFullSeconds != nil {
			fmt.Fprintf(w, "cyberfield_observation_time_to_full_seconds %g\n", *c.TimeToFullSeconds)
		}
	}
}

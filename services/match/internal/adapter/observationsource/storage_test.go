package observationsource

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestStorageHealthIsIndependentOfSubscription(t *testing.T) {
	s, err := New(Config{Base: t.TempDir(), SegmentBytes: 1024, TotalBytes: 4096, MaxOpen: 1, ObserverReady: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	s.SetSubscribed(true)
	s.router.capturing.Store(true)
	s.capacity.Store(&observationarchive.CapacitySnapshot{CheckedAt: time.Now(), Reason: observationarchive.NearCapacity})
	if h := s.HealthSnapshot(); !h.Ready || h.Reason != observationarchive.NearCapacity {
		t.Fatal(h)
	}
	s.capacity.Store(&observationarchive.CapacitySnapshot{CheckedAt: time.Now().Add(-time.Minute)})
	if h := s.HealthSnapshot(); h.Ready || h.Reason != "archive_capacity_stale" {
		t.Fatal(h)
	}
	s.setStorageFailure(observationarchive.ErrArchiveQuota)
	w := httptest.NewRecorder()
	s.Health(w, httptest.NewRequest("GET", "/health", nil))
	if w.Code != 503 || !strings.Contains(w.Body.String(), "archive_quota_exhausted") {
		t.Fatal(w.Body.String())
	}
	w = httptest.NewRecorder()
	s.Metrics(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), "capture_available 0") {
		t.Fatal(w.Body.String())
	}
}
func TestSourceStorageConfigFailsBeforeCapture(t *testing.T) {
	base := t.TempDir()
	_, err := New(Config{Base: base, SegmentBytes: 1024, TotalBytes: 4096, MaxOpen: 1, Storage: &observationarchive.StorageConfig{Base: base, HostPath: "/", MountInfo: "/proc/self/mountinfo", VolumeID: "test"}})
	if err == nil {
		t.Fatal("system filesystem accepted")
	}
}

func TestCapacitySnapshotReadersCannotMutatePublishedState(t *testing.T) {
	s, err := New(Config{Base: t.TempDir(), SegmentBytes: 1024, TotalBytes: 4096, MaxOpen: 1})
	if err != nil {
		t.Fatal(err)
	}
	eta := 10.0
	s.capacity.Store(&observationarchive.CapacitySnapshot{CheckedAt: time.Now(), UsedBytes: 12, TimeToFullSeconds: &eta})
	copy := s.HealthSnapshot()
	copy.Capacity.UsedBytes = 999
	*copy.Capacity.TimeToFullSeconds = 999
	current := s.HealthSnapshot()
	if current.Capacity.UsedBytes != 12 || *current.Capacity.TimeToFullSeconds != 10 {
		t.Fatal("snapshot mutated shared capacity")
	}
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = s.HealthSnapshot()
			}
		}()
	}
	for j := 0; j < 100; j++ {
		s.capacity.Store(&observationarchive.CapacitySnapshot{CheckedAt: time.Now(), UsedBytes: int64(j)})
	}
	wg.Wait()
	s.setStorageFailure(observationarchive.ErrArchiveQuota)
	s.setStorageFailure(io.ErrClosedPipe)
	if s.HealthSnapshot().Reason != observationarchive.QuotaExhausted {
		t.Fatal("shutdown error hid initial quota failure")
	}
}

func TestIdleRestartMetricsIncludeRetainedBytes(t *testing.T) {
	s, err := New(Config{Base: t.TempDir(), SegmentBytes: 1024, TotalBytes: 4096, MaxOpen: 1})
	if err != nil {
		t.Fatal(err)
	}
	s.initialUsed = 3500
	w := httptest.NewRecorder()
	s.Metrics(w, httptest.NewRequest("GET", "/metrics", nil))
	if !strings.Contains(w.Body.String(), "sysfield_observation_archive_bytes 3500\n") {
		t.Fatal(w.Body.String())
	}
}

func TestSourceSealerStopsBeforeOwnershipRelease(t *testing.T) {
	base := t.TempDir()
	source, err := New(Config{Base: base, SegmentBytes: 1, TotalBytes: 1 << 20, MaxOpen: 1, SealInterval: time.Millisecond, ObserverReady: func() bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	input, output := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- source.Run(input) }()
	output.Close()
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	second, err := New(Config{Base: base, SegmentBytes: 1, TotalBytes: 1 << 20, MaxOpen: 1, SealInterval: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	if err = second.Run(strings.NewReader("")); err != nil {
		t.Fatal("source ownership not released", err)
	}
}

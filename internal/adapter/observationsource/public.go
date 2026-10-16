// Package observationsource is embedded into the sensor process. It is the
// sole writer of the canonical committed archive; consumers never subscribe
// to a second live stream or copy records into another evidence store.
package observationsource

import (
	"context"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/adapter/observationarchive"
	"io"
	"net/http"
	"sync/atomic"
)

type Config struct {
	Storage                  *observationarchive.StorageConfig
	Base                     string
	SegmentBytes, TotalBytes int64
	MaxOpen                  int
	ObserverReady            func() bool
}
type Source struct {
	storage       *observationarchive.StorageConfig
	capacity      atomic.Pointer[observationarchive.CapacitySnapshot]
	failure       atomic.Pointer[captureFailure]
	initialUsed   int64
	gate          identityGate
	router        *router
	subscribed    atomic.Bool
	observerReady func() bool
}

func New(cfg Config) (*Source, error) {
	if cfg.Base == "" || cfg.SegmentBytes <= 0 || cfg.TotalBytes <= 0 || cfg.MaxOpen <= 0 {
		return nil, fmt.Errorf("invalid source archive limits")
	}
	r := newRouter(cfg.Base)
	r.maxBytes = cfg.SegmentBytes
	r.totalBytes = cfg.TotalBytes
	r.maxOpenFiles = cfg.MaxOpen
	s := &Source{router: r, observerReady: cfg.ObserverReady}
	if cfg.Storage != nil {
		copy := *cfg.Storage
		if copy.Base != cfg.Base {
			return nil, fmt.Errorf("archive mount root mismatch")
		}
		initial, err := copy.Preflight()
		if err != nil {
			return nil, err
		}
		initial = observationarchive.WithUsage(initial, observationarchive.CapacitySnapshot{}, initial.UsedBytes, cfg.TotalBytes, copy.MinFreeBytes)
		if initial.Reason == observationarchive.QuotaExhausted {
			return nil, observationarchive.ErrArchiveQuota
		}
		s.storage = &copy
		s.initialUsed = initial.UsedBytes
		s.capacity.Store(&initial)
	}
	return s, nil
}

// Run reads only the in-process sensor export pipe. It is not an external
// subscriber and its lifetime is the sensor's lifetime.
func (s *Source) Run(input io.Reader) (result error) {
	defer func() {
		if result != nil {
			s.setStorageFailure(result)
		}
	}()
	lock, err := lockArchive(s.router.base)
	if err != nil {
		return err
	}
	defer lock.Close()
	return s.router.run(input)
}
func (s *Source) SetSubscribed(ready bool) { s.subscribed.Store(ready) }

func (s *Source) Metrics(w http.ResponseWriter, r *http.Request) {
	s.router.metricsReadyUsage(w, r, s.HealthSnapshot().Ready, s.initialUsed)
	s.storageMetrics(w)
	s.gate.metrics(w)
}
func (s *Source) Ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if health := s.HealthSnapshot(); !health.Ready {
		return fmt.Errorf("%s", health.Reason)
	}
	return nil
}

func (s *Source) sensorReady() bool { return s.observerReady != nil && s.observerReady() }

// Package observationsource is embedded into the sensor process. It is the
// sole writer of the canonical committed archive; consumers never subscribe
// to a second live stream or copy records into another evidence store.
package observationsource

import (
	"context"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"io"
	"net/http"
	"sync/atomic"
	"time"
)

type Config struct {
	Storage                  *observationarchive.StorageConfig
	Base                     string
	SegmentBytes, TotalBytes int64
	MaxOpen                  int
	ObserverReady            func() bool
	SealInterval             time.Duration
}
type Source struct {
	preencoded     atomic.Uint64
	encodeExcluded atomic.Uint64
	sealInterval   time.Duration
	sealFailed     atomic.Bool
	storage        *observationarchive.StorageConfig
	capacity       atomic.Pointer[observationarchive.CapacitySnapshot]
	failure        atomic.Pointer[captureFailure]
	initialUsed    int64
	gate           identityGate
	router         *router
	subscribed     atomic.Bool
	observerReady  func() bool
}

func New(cfg Config) (*Source, error) {
	if cfg.Base == "" || cfg.SegmentBytes <= 0 || cfg.TotalBytes <= 0 || cfg.MaxOpen <= 0 {
		return nil, fmt.Errorf("invalid source archive limits")
	}
	r := newRouter(cfg.Base)
	r.maxBytes = cfg.SegmentBytes
	r.totalBytes = cfg.TotalBytes
	r.maxOpenFiles = cfg.MaxOpen
	s := &Source{router: r, observerReady: cfg.ObserverReady, sealInterval: cfg.SealInterval}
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
	// This writer is shared by capture and maintenance, initialized only after
	// acquiring exclusive source ownership. The sealer stops before lock release.
	s.router.mu.Lock()
	if s.router.archive == nil {
		s.router.archive = observationarchive.NewWriter(s.router.base, s.router.maxBytes, s.router.maxOpenFiles)
		s.router.archive.SetTotalLimit(s.router.totalBytes)
	}
	writer := s.router.archive
	s.router.mu.Unlock()
	if s.sealInterval > 0 {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			defer close(done)
			ticker := time.NewTicker(s.sealInterval)
			defer ticker.Stop()
			for {
				if err := writer.SealRetired(ctx); err != nil && ctx.Err() == nil {
					s.sealFailed.Store(true)
				} else if ctx.Err() == nil {
					s.sealFailed.Store(false)
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		}()
		defer func() { cancel(); <-done }()
	}
	return s.router.run(input)
}
func (s *Source) SetSubscribed(ready bool) { s.subscribed.Store(ready) }

func (s *Source) Metrics(w http.ResponseWriter, r *http.Request) {
	s.router.metricsReadyUsage(w, r, s.HealthSnapshot().Ready, s.initialUsed)
	s.storageMetrics(w)
	failed := 0
	if s.sealFailed.Load() {
		failed = 1
	}
	fmt.Fprintf(w, "sysfield_observation_seal_failed %d\n", failed)
	s.gate.metrics(w)
	fmt.Fprintf(w, "sysfield_observation_preencode_decisions_total{decision=\"owned\"} %d\nsysfield_observation_preencode_decisions_total{decision=\"unowned_or_unresolved\"} %d\n", s.preencoded.Load(), s.encodeExcluded.Load())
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

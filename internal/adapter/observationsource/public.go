// Package observationsource is embedded into the sensor process. It is the
// sole writer of the canonical committed archive; consumers never subscribe
// to a second live stream or copy records into another evidence store.
package observationsource

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
)

type Config struct {
	Base                     string
	SegmentBytes, TotalBytes int64
	MaxOpen                  int
	ObserverReady            func() bool
}
type Source struct {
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
	return &Source{router: r, observerReady: cfg.ObserverReady}, nil
}

// Run reads only the in-process sensor export pipe. It is not an external
// subscriber and its lifetime is the sensor's lifetime.
func (s *Source) Run(input io.Reader) error {
	lock, err := lockArchive(s.router.base)
	if err != nil {
		return err
	}
	defer lock.Close()
	return s.router.run(input)
}
func (s *Source) SetSubscribed(ready bool) { s.subscribed.Store(ready) }

func (s *Source) Metrics(w http.ResponseWriter, r *http.Request) {
	s.router.metricsReady(w, r, s.subscribed.Load() && s.sensorReady())
	s.gate.metrics(w)
}
func (s *Source) Ready(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !s.sensorReady() || !s.subscribed.Load() || !s.router.capturing.Load() || s.router.lookupFailed.Load() {
		return fmt.Errorf("sensor archive capture unavailable")
	}
	return nil
}

func (s *Source) sensorReady() bool { return s.observerReady != nil && s.observerReady() }

package observationexport

import (
	"context"
	"errors"
	"sync"
)

// ErrUnavailable means a host that may hold the archive could not be asked.
// It is never reported as ErrNotCaptured: missing evidence is not absence.
var ErrUnavailable = errors.New("archive source unavailable")

// Source is one place a committed archive can live: this host or a worker host.
type Source struct {
	Name   string
	Reader Reader
}

// Federated reads a topology's archive from whichever source holds it. Each
// execution host is the sole writer of the archives of its own topologies, so
// the holder is found by asking rather than tracked: it keeps working after
// the topology is destroyed and its placement record is gone.
type Federated struct {
	sources []Source
	mu      sync.Mutex
	holder  map[string]int // topology → index of the source last seen holding it
}

const maxKnownHolders = 4096

func NewFederated(sources ...Source) *Federated {
	return &Federated{sources: sources, holder: map[string]int{}}
}

func (f *Federated) Open(ctx context.Context, topology string, snapshot *Snapshot, position Position) (Stream, error) {
	if known, ok := f.known(topology); ok {
		stream, err := f.sources[known].Reader.Open(ctx, topology, snapshot, position)
		if !errors.Is(err, ErrNotCaptured) {
			return stream, err
		}
		f.forget(topology)
	}
	unavailable := false
	for index, source := range f.sources {
		stream, err := source.Reader.Open(ctx, topology, snapshot, position)
		switch {
		case err == nil:
			f.remember(topology, index)
			return stream, nil
		case errors.Is(err, ErrNotCaptured):
		case errors.Is(err, ErrChanged), errors.Is(err, ErrUnsupported):
			// This source holds the archive; its verdict is final.
			f.remember(topology, index)
			return nil, err
		case ctx.Err() != nil:
			return nil, ctx.Err()
		default:
			unavailable = true
		}
	}
	if unavailable {
		return nil, ErrUnavailable
	}
	return nil, ErrNotCaptured
}

func (f *Federated) known(topology string) (int, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	index, ok := f.holder[topology]
	return index, ok
}

func (f *Federated) remember(topology string, index int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.holder) >= maxKnownHolders {
		f.holder = map[string]int{}
	}
	f.holder[topology] = index
}

func (f *Federated) forget(topology string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.holder, topology)
}

var _ Reader = (*Federated)(nil)

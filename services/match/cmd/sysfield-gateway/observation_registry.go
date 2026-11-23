package main

import (
	"context"
	"errors"
	"log"
	"sync/atomic"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationlink"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/workerregistry"
)

// liveObservation is the gateway's view of the worker observation links. Both uses of the link token follow
// it: reading a worker's archive, and recognising which worker is pushing into /internal/observation-ingest.
// Replace swaps the whole set at once; a request that already picked its reader finishes on it.
type liveObservation struct {
	local   observationexport.Reader
	current atomic.Pointer[observationState]
}

type observationState struct {
	reader   observationexport.Reader
	identify func(string) (string, bool)
	workers  int
}

func newLiveObservation(local observationexport.Reader, workers []observationlink.Worker) (*liveObservation, error) {
	l := &liveObservation{local: local}
	return l, l.Replace(workers)
}

func (l *liveObservation) Replace(workers []observationlink.Worker) error {
	state := &observationState{reader: l.local, identify: observationlink.Identify(workers), workers: len(workers)}
	if len(workers) > 0 {
		sources := []observationexport.Source{{Name: "local", Reader: l.local}}
		for _, w := range workers {
			client, err := observationlink.NewClient(w.URL, w.Token, nil)
			if err != nil {
				return err
			}
			sources = append(sources, observationexport.Source{Name: w.Name, Reader: client})
		}
		state.reader = observationexport.NewFederated(sources...)
	}
	l.current.Store(state)
	return nil
}

func (l *liveObservation) Open(ctx context.Context, topology string, snapshot *observationexport.Snapshot, position observationexport.Position) (observationexport.Stream, error) {
	return l.current.Load().reader.Open(ctx, topology, snapshot, position)
}

func (l *liveObservation) Identify(header string) (string, bool) {
	return l.current.Load().identify(header)
}

type epochStore interface {
	Epoch(context.Context) (int64, error)
	Snapshot(context.Context) (workerregistry.Snapshot, error)
}

// followRegistry reloads the observation links when the database registry's epoch moves. A snapshot whose links
// do not parse is refused and the old set stays.
func followRegistry(ctx context.Context, store epochStore, live *liveObservation, epoch int64, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			next, err := reloadObservation(ctx, store, live, epoch)
			if err != nil {
				log.Printf("worker registry: keeping the current observation links: %v", err)
				continue
			}
			epoch = next
		}
	}
}

func reloadObservation(ctx context.Context, store epochStore, live *liveObservation, epoch int64) (int64, error) {
	now, err := store.Epoch(ctx)
	if err != nil {
		return epoch, err
	}
	if now == epoch {
		return epoch, nil
	}
	snap, err := store.Snapshot(ctx)
	if err != nil {
		return epoch, err
	}
	if !snap.HasServing() {
		return epoch, errors.New("the registry has no serving worker")
	}
	workers, err := observationlink.ParseWorkers(snap.ObservationJSON())
	if err != nil {
		return epoch, err
	}
	if err := live.Replace(workers); err != nil {
		return epoch, err
	}
	log.Printf("worker registry: observation links updated at epoch %d (%d workers)", snap.Epoch, len(workers))
	return snap.Epoch, nil
}

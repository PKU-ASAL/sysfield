// Package placement records which execution host each topology runs on.
package placement

import (
	"context"
	"errors"
	"sync"
	"time"

	core "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/placement"
)

// Registry lists the configured workers with their current availability.
type Registry interface {
	Workers(context.Context) []core.Worker
}

// Admitter asks one worker's runtime whether it would admit this very environment now. It is a reading, not a
// reservation, and any failure to answer is core.FitUnknown, never a refusal.
type Admitter interface {
	Admit(ctx context.Context, worker, topology, revision string, inputs map[string]string) core.Fit
}

// Store keeps one immutable placement per topology. Existing returns the worker already on record. PlaceState
// returns that worker too, or records the one choose returns; it serialises concurrent placements and hands choose
// the state it read under that lock: live environments per worker, the environments placed but not yet accepted by
// their runtime, the worker of the assignment's most recent earlier placement and the administrator's hint.
type Store interface {
	Existing(ctx context.Context, topology string) (worker string, placed bool, err error)
	PlaceState(ctx context.Context, assignmentID, topology string, choose func(core.State) (string, error)) (string, error)
}

type UseCase struct {
	registry Registry
	store    Store
	admit    Admitter
}

func New(registry Registry, store Store) *UseCase { return &UseCase{registry: registry, store: store} }

// WithAdmission lets placement ask each candidate runtime about the environment before choosing.
func (u *UseCase) WithAdmission(admit Admitter) *UseCase {
	u.admit = admit
	return u
}

const admissionTimeout = 3 * time.Second

// Place is idempotent per topology. It returns core.ErrNoEligibleWorker when no worker may take the topology now;
// nothing is recorded in that case. revision and inputs are what the Apply will carry: with them, each candidate's
// runtime is asked whether it would admit exactly this environment, so a worker that has no room for it is not
// chosen and the environment waits instead of being placed where its runtime would refuse it for good.
func (u *UseCase) Place(ctx context.Context, assignmentID, topology, revision string, inputs map[string]string) (string, error) {
	if assignmentID == "" || topology == "" {
		return "", errors.New("placement: assignment and topology required")
	}
	// A retry of a placed topology costs no questions.
	if worker, placed, err := u.store.Existing(ctx, topology); err != nil {
		return "", err
	} else if placed {
		return worker, nil
	}
	// Probe before entering the store, which holds a lock while it chooses.
	workers := u.registry.Workers(ctx)
	if u.admit != nil && revision != "" {
		u.ask(ctx, workers, topology, revision, inputs)
	}
	return u.store.PlaceState(ctx, assignmentID, topology, func(state core.State) (string, error) {
		for i := range workers {
			workers[i].Unsettled = state.Unsettled[workers[i].Name]
		}
		return core.Choose(workers, state.Load, state.Previous, state.Hint)
	})
}

// ask puts each candidate's answer in its Fit, in parallel and bounded in time. A worker that cannot take new
// environments at all (unavailable, cordoned) has nothing to say about this one and is not asked.
func (u *UseCase) ask(ctx context.Context, workers []core.Worker, topology, revision string, inputs map[string]string) {
	askCtx, cancel := context.WithTimeout(ctx, admissionTimeout)
	defer cancel()
	var wg sync.WaitGroup
	for i := range workers {
		if !workers[i].Available || workers[i].Cordoned {
			continue
		}
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			workers[i].Fit = u.admit.Admit(askCtx, workers[i].Name, topology, revision, inputs)
		}(i)
	}
	wg.Wait()
}

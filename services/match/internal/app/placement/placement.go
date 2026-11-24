// Package placement records which execution host each topology runs on.
package placement

import (
	"context"
	"errors"

	core "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/placement"
)

// Registry lists the configured workers with their current availability.
type Registry interface {
	Workers(context.Context) []core.Worker
}

// Store keeps one immutable placement per topology. Place returns the worker
// already on record, or records the one choose returns; it serialises
// concurrent placements and hands choose the live environment count per
// worker, the worker of the assignment's most recent earlier placement and the
// administrator's hint recorded with this topology's generation, if any.
type Store interface {
	Place(ctx context.Context, assignmentID, topology string, choose func(load map[string]int, previous string, hint core.Hint) (string, error)) (string, error)
}

type UseCase struct {
	registry Registry
	store    Store
}

func New(registry Registry, store Store) *UseCase { return &UseCase{registry: registry, store: store} }

// Place is idempotent per topology. It returns core.ErrNoEligibleWorker when
// no worker may take the topology now; nothing is recorded in that case.
func (u *UseCase) Place(ctx context.Context, assignmentID, topology string) (string, error) {
	if assignmentID == "" || topology == "" {
		return "", errors.New("placement: assignment and topology required")
	}
	// Probe before entering the store, which holds a lock while it chooses.
	workers := u.registry.Workers(ctx)
	return u.store.Place(ctx, assignmentID, topology, func(load map[string]int, previous string, hint core.Hint) (string, error) {
		return core.Choose(workers, load, previous, hint)
	})
}

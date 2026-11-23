// Package placement decides which execution host receives a new environment.
//
// Every worker runs its own complete runtime, so nothing below this layer can
// choose between hosts. The decision is made once per topology, recorded
// before the first request is sent, and never revisited: a topology lives and
// is cleaned up on the worker it was placed on.
package placement

import (
	"errors"
	"sort"
)

// ErrNoEligibleWorker means no registered worker may take a new environment
// now. Callers retry; they never fall back to an arbitrary host.
var ErrNoEligibleWorker = errors.New("no eligible worker")

// Worker is one execution host as the registry and its last probe describe it.
type Worker struct {
	Name string
	// Capacity is the largest number of live environments the operator allows
	// on this worker; zero leaves admission to the worker's own runtime.
	Capacity int
	// Cordoned workers keep the environments they have and receive no new ones.
	Cordoned bool
	// Available reports whether the worker's runtime answered recently.
	Available bool
}

// Hint is an administrator's request about where the next generation of one
// assignment goes. It applies to that generation only and is never read again
// once the placement is recorded.
type Hint struct {
	// Mode is "" (no hint), "require" (only Worker may take it) or "avoid"
	// (anything but Worker may).
	Mode   string
	Worker string
}

const (
	HintRequire = "require"
	HintAvoid   = "avoid"
)

// Choose picks the worker for a new topology. load counts live environments
// per worker. previous is the worker that held the same assignment's earlier
// generation: staying there keeps images cached and operator attention in one
// place, so it wins whenever it can still take work. Otherwise the least
// loaded eligible worker is chosen, ties broken by name.
//
// A hint narrows the candidates and never widens them: a required worker that
// is unavailable, cordoned or full means no eligible worker now, not another
// worker.
func Choose(workers []Worker, load map[string]int, previous string, hint Hint) (string, error) {
	if hint.Mode == HintRequire {
		previous = ""
	}
	eligible := make([]Worker, 0, len(workers))
	for _, worker := range workers {
		if !worker.Available || worker.Cordoned || (worker.Capacity > 0 && load[worker.Name] >= worker.Capacity) {
			continue
		}
		if (hint.Mode == HintRequire && worker.Name != hint.Worker) || (hint.Mode == HintAvoid && worker.Name == hint.Worker) {
			continue
		}
		if worker.Name == previous {
			return previous, nil
		}
		eligible = append(eligible, worker)
	}
	if len(eligible) == 0 {
		return "", ErrNoEligibleWorker
	}
	sort.Slice(eligible, func(i, j int) bool {
		if load[eligible[i].Name] != load[eligible[j].Name] {
			return load[eligible[i].Name] < load[eligible[j].Name]
		}
		return eligible[i].Name < eligible[j].Name
	})
	return eligible[0].Name, nil
}

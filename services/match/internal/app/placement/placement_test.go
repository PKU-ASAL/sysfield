package placement

import (
	"context"
	"errors"
	"testing"

	core "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/placement"
)

type registry struct {
	workers []core.Worker
	calls   int
}

func (r *registry) Workers(context.Context) []core.Worker { r.calls++; return r.workers }

type store struct {
	placed         map[string]string
	load           map[string]int
	previous       string
	registryCalls  *int
	callsWhenAsked int
}

func (s *store) Place(_ context.Context, _, topology string, choose func(map[string]int, string, core.Hint) (string, error)) (string, error) {
	if worker, ok := s.placed[topology]; ok {
		return worker, nil
	}
	if s.registryCalls != nil {
		s.callsWhenAsked = *s.registryCalls
	}
	worker, err := choose(s.load, s.previous, core.Hint{})
	if err != nil {
		return "", err
	}
	s.placed[topology] = worker
	return worker, nil
}

func available(names ...string) []core.Worker {
	out := []core.Worker{}
	for _, name := range names {
		out = append(out, core.Worker{Name: name, Available: true})
	}
	return out
}

func TestANewTopologyGoesToTheWorkerThePolicyChoosesFromRecordedLoad(t *testing.T) {
	s := &store{placed: map[string]string{}, load: map[string]int{"worker-a": 3}}
	got, err := New(&registry{workers: available("worker-a", "worker-b")}, s).Place(context.Background(), "assign-1", "cf-x-g0")
	if err != nil || got != "worker-b" || s.placed["cf-x-g0"] != "worker-b" {
		t.Fatalf("got %q, %v, %v", got, err, s.placed)
	}
}

func TestAPlacedTopologyKeepsItsWorkerWhateverTheRegistrySaysNow(t *testing.T) {
	s := &store{placed: map[string]string{"cf-x-g0": "worker-a"}}
	got, err := New(&registry{}, s).Place(context.Background(), "assign-1", "cf-x-g0")
	if err != nil || got != "worker-a" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestTheNextGenerationPrefersTheWorkerOfThePreviousOne(t *testing.T) {
	s := &store{placed: map[string]string{}, load: map[string]int{"worker-b": 9}, previous: "worker-b"}
	got, err := New(&registry{workers: available("worker-a", "worker-b")}, s).Place(context.Background(), "assign-1", "cf-x-g1")
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestNoEligibleWorkerRecordsNothing(t *testing.T) {
	s := &store{placed: map[string]string{}}
	_, err := New(&registry{workers: []core.Worker{{Name: "worker-a"}}}, s).Place(context.Background(), "assign-1", "cf-x-g0")
	if !errors.Is(err, core.ErrNoEligibleWorker) || len(s.placed) != 0 {
		t.Fatalf("got %v, %v", err, s.placed)
	}
}

// The store serialises placements; a slow probe of the workers must not
// happen while it holds that lock.
func TestWorkersAreProbedBeforeTheStoreIsAsked(t *testing.T) {
	r := &registry{workers: available("worker-a")}
	s := &store{placed: map[string]string{}, registryCalls: &r.calls}
	if _, err := New(r, s).Place(context.Background(), "assign-1", "cf-x-g0"); err != nil {
		t.Fatal(err)
	}
	if r.calls != 1 || s.callsWhenAsked != 1 {
		t.Fatalf("registry calls %d, seen by store %d", r.calls, s.callsWhenAsked)
	}
}

func TestAnAssignmentAndATopologyAreRequired(t *testing.T) {
	u := New(&registry{workers: available("worker-a")}, &store{placed: map[string]string{}})
	for _, pair := range [][2]string{{"", "cf-x-g0"}, {"assign-1", ""}} {
		if _, err := u.Place(context.Background(), pair[0], pair[1]); err == nil {
			t.Fatalf("accepted %v", pair)
		}
	}
}

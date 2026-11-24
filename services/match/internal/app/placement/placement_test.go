package placement

import (
	"context"
	"errors"
	"sort"
	"sync"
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
	unsettled      map[string]int
	previous       string
	registryCalls  *int
	callsWhenAsked int
}

func (s *store) Existing(_ context.Context, topology string) (string, bool, error) {
	worker, ok := s.placed[topology]
	return worker, ok, nil
}

func (s *store) PlaceState(_ context.Context, _, topology string, choose func(core.State) (string, error)) (string, error) {
	if worker, ok := s.placed[topology]; ok {
		return worker, nil
	}
	if s.registryCalls != nil {
		s.callsWhenAsked = *s.registryCalls
	}
	worker, err := choose(core.State{Load: s.load, Unsettled: s.unsettled, Previous: s.previous})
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
	got, err := New(&registry{workers: available("worker-a", "worker-b")}, s).Place(context.Background(), "assign-1", "cf-x-g0", "", nil)
	if err != nil || got != "worker-b" || s.placed["cf-x-g0"] != "worker-b" {
		t.Fatalf("got %q, %v, %v", got, err, s.placed)
	}
}

func TestAPlacedTopologyKeepsItsWorkerWhateverTheRegistrySaysNow(t *testing.T) {
	s := &store{placed: map[string]string{"cf-x-g0": "worker-a"}}
	got, err := New(&registry{}, s).Place(context.Background(), "assign-1", "cf-x-g0", "", nil)
	if err != nil || got != "worker-a" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestTheNextGenerationPrefersTheWorkerOfThePreviousOne(t *testing.T) {
	s := &store{placed: map[string]string{}, load: map[string]int{"worker-b": 9}, previous: "worker-b"}
	got, err := New(&registry{workers: available("worker-a", "worker-b")}, s).Place(context.Background(), "assign-1", "cf-x-g1", "", nil)
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestNoEligibleWorkerRecordsNothing(t *testing.T) {
	s := &store{placed: map[string]string{}}
	_, err := New(&registry{workers: []core.Worker{{Name: "worker-a"}}}, s).Place(context.Background(), "assign-1", "cf-x-g0", "", nil)
	if !errors.Is(err, core.ErrNoEligibleWorker) || len(s.placed) != 0 {
		t.Fatalf("got %v, %v", err, s.placed)
	}
}

// The store serialises placements; a slow probe of the workers must not
// happen while it holds that lock.
func TestWorkersAreProbedBeforeTheStoreIsAsked(t *testing.T) {
	r := &registry{workers: available("worker-a")}
	s := &store{placed: map[string]string{}, registryCalls: &r.calls}
	if _, err := New(r, s).Place(context.Background(), "assign-1", "cf-x-g0", "", nil); err != nil {
		t.Fatal(err)
	}
	if r.calls != 1 || s.callsWhenAsked != 1 {
		t.Fatalf("registry calls %d, seen by store %d", r.calls, s.callsWhenAsked)
	}
}

func TestAnAssignmentAndATopologyAreRequired(t *testing.T) {
	u := New(&registry{workers: available("worker-a")}, &store{placed: map[string]string{}})
	for _, pair := range [][2]string{{"", "cf-x-g0"}, {"assign-1", ""}} {
		if _, err := u.Place(context.Background(), pair[0], pair[1], "", nil); err == nil {
			t.Fatalf("accepted %v", pair)
		}
	}
}

// admitter answers, per worker, whether it would admit the environment, and records what it was asked.
type admitter struct {
	answers map[string]core.Fit
	asked   []string
	revs    []string
	inputs  []map[string]string
	mu      sync.Mutex
}

func (a *admitter) Admit(_ context.Context, worker, _ string, revision string, inputs map[string]string) core.Fit {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked = append(a.asked, worker)
	a.revs = append(a.revs, revision)
	a.inputs = append(a.inputs, inputs)
	return a.answers[worker]
}

func TestEachCandidateIsAskedWhetherItWouldAdmitThisEnvironmentAndAnAnswerOfNoRulesItOut(t *testing.T) {
	s := &store{placed: map[string]string{}}
	a := &admitter{answers: map[string]core.Fit{"worker-a": core.FitNo, "worker-b": core.FitYes}}
	in := map[string]string{"flag": "x"}
	got, err := New(&registry{workers: available("worker-a", "worker-b", "worker-c")}, s).WithAdmission(a).Place(context.Background(), "assign-1", "cf-x-g0", "sha256:rev", in)
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q, %v", got, err)
	}
	sort.Strings(a.asked)
	if len(a.asked) != 3 || a.asked[0] != "worker-a" || a.revs[0] != "sha256:rev" || a.inputs[0]["flag"] != "x" {
		t.Fatalf("every candidate is asked about this revision with these inputs: %v %v", a.asked, a.revs)
	}
}

func TestAWorkerThatCannotTakeNewEnvironmentsIsNotAskedAtAll(t *testing.T) {
	s := &store{placed: map[string]string{}}
	a := &admitter{answers: map[string]core.Fit{}}
	workers := []core.Worker{{Name: "worker-a", Available: true, Cordoned: true}, {Name: "worker-b"}, {Name: "worker-c", Available: true}}
	if _, err := New(&registry{workers: workers}, s).WithAdmission(a).Place(context.Background(), "assign-1", "cf-x-g0", "sha256:rev", nil); err != nil {
		t.Fatal(err)
	}
	if len(a.asked) != 1 || a.asked[0] != "worker-c" {
		t.Fatalf("a cordoned or unavailable worker has nothing to say about a new environment: %v", a.asked)
	}
}

func TestNobodyIsAskedAboutATopologyThatIsAlreadyPlacedNorWithoutARevision(t *testing.T) {
	a := &admitter{answers: map[string]core.Fit{}}
	s := &store{placed: map[string]string{"cf-x-g0": "worker-a"}}
	if got, err := New(&registry{workers: available("worker-a", "worker-b")}, s).WithAdmission(a).Place(context.Background(), "assign-1", "cf-x-g0", "sha256:rev", nil); err != nil || got != "worker-a" || len(a.asked) != 0 {
		t.Fatalf("a retry of a placed topology costs no questions: %q %v %v", got, err, a.asked)
	}
	s = &store{placed: map[string]string{}}
	if _, err := New(&registry{workers: available("worker-a")}, s).WithAdmission(a).Place(context.Background(), "assign-1", "cf-x-g1", "", nil); err != nil || len(a.asked) != 0 {
		t.Fatalf("without a revision there is nothing to ask about: %v %v", err, a.asked)
	}
}

func TestWhatIsStillInFlightOnAWorkerReachesThePolicyInsideTheStoresLock(t *testing.T) {
	s := &store{placed: map[string]string{}, unsettled: map[string]int{"worker-a": 1}}
	a := &admitter{answers: map[string]core.Fit{"worker-a": core.FitYes, "worker-b": core.FitYes}}
	got, err := New(&registry{workers: available("worker-a", "worker-b")}, s).WithAdmission(a).Place(context.Background(), "assign-1", "cf-x-g0", "sha256:rev", nil)
	if err != nil || got != "worker-b" {
		t.Fatalf("worker-a's yes does not count what it has not accepted yet: got %q, %v", got, err)
	}
	s = &store{placed: map[string]string{}, unsettled: map[string]int{"worker-a": 1, "worker-b": 1}}
	if _, err := New(&registry{workers: available("worker-a", "worker-b")}, s).WithAdmission(a).Place(context.Background(), "assign-2", "cf-y-g0", "sha256:rev", nil); !errors.Is(err, core.ErrNoEligibleWorker) {
		t.Fatalf("with every answer out of date the environment waits for the next round: %v", err)
	}
}

func TestWithoutAnAdmitterThePolicyIsExactlyTheOldOne(t *testing.T) {
	s := &store{placed: map[string]string{}, load: map[string]int{"worker-a": 3}}
	got, err := New(&registry{workers: available("worker-a", "worker-b")}, s).Place(context.Background(), "assign-1", "cf-x-g0", "sha256:rev", nil)
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q, %v", got, err)
	}
}

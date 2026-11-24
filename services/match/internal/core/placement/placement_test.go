package placement

import (
	"errors"
	"testing"
)

func workers(names ...string) []Worker {
	out := make([]Worker, 0, len(names))
	for _, name := range names {
		out = append(out, Worker{Name: name, Available: true})
	}
	return out
}

func TestTheLeastLoadedWorkerIsChosen(t *testing.T) {
	got, err := Choose(workers("worker-a", "worker-b", "worker-c"), map[string]int{"worker-a": 2, "worker-b": 1, "worker-c": 3}, "", Hint{})
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestEqualLoadIsBrokenByNameSoTheChoiceIsStable(t *testing.T) {
	for range 20 {
		got, err := Choose(workers("worker-c", "worker-a", "worker-b"), map[string]int{}, "", Hint{})
		if err != nil || got != "worker-a" {
			t.Fatalf("got %q, %v", got, err)
		}
	}
}

func TestAnEnvironmentStaysOnItsPreviousWorkerEvenWhenAnotherIsEmptier(t *testing.T) {
	got, err := Choose(workers("worker-a", "worker-b"), map[string]int{"worker-a": 5}, "worker-a", Hint{})
	if err != nil || got != "worker-a" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestAPreviousWorkerThatCannotTakeWorkIsNotPreferred(t *testing.T) {
	cases := map[string][]Worker{
		"unavailable": {{Name: "worker-a"}, {Name: "worker-b", Available: true}},
		"cordoned":    {{Name: "worker-a", Available: true, Cordoned: true}, {Name: "worker-b", Available: true}},
		"full":        {{Name: "worker-a", Available: true, Capacity: 1}, {Name: "worker-b", Available: true}},
		"unknown":     {{Name: "worker-b", Available: true}},
	}
	for name, candidates := range cases {
		got, err := Choose(candidates, map[string]int{"worker-a": 1}, "worker-a", Hint{})
		if err != nil || got != "worker-b" {
			t.Fatalf("%s: got %q, %v", name, got, err)
		}
	}
}

func TestCapacityCountsEnvironmentsAndZeroMeansUnlimited(t *testing.T) {
	limited := []Worker{{Name: "worker-a", Available: true, Capacity: 2}, {Name: "worker-b", Available: true}}
	got, err := Choose(limited, map[string]int{"worker-a": 2, "worker-b": 40}, "", Hint{})
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q, %v", got, err)
	}
	got, err = Choose(limited, map[string]int{"worker-a": 1, "worker-b": 40}, "", Hint{})
	if err != nil || got != "worker-a" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestNoEligibleWorkerIsAnErrorNotAGuess(t *testing.T) {
	cases := map[string][]Worker{
		"none":        nil,
		"unavailable": {{Name: "worker-a"}},
		"cordoned":    {{Name: "worker-a", Available: true, Cordoned: true}},
		"full":        {{Name: "worker-a", Available: true, Capacity: 1}},
	}
	for name, candidates := range cases {
		got, err := Choose(candidates, map[string]int{"worker-a": 1}, "", Hint{})
		if !errors.Is(err, ErrNoEligibleWorker) || got != "" {
			t.Fatalf("%s: got %q, %v", name, got, err)
		}
	}
}

func TestRequireHintPicksOnlyThatWorkerAndIgnoresThePreviousOne(t *testing.T) {
	ws := workers("worker-a", "worker-b", "worker-c")
	got, err := Choose(ws, map[string]int{"worker-b": 9}, "worker-a", Hint{HintRequire, "worker-b"})
	if err != nil || got != "worker-b" {
		t.Fatalf("require must beat the stay-where-you-were preference and the least-loaded rule: %q %v", got, err)
	}
}

func TestRequireHintNeverFallsBackToAnotherWorker(t *testing.T) {
	cases := map[string][]Worker{
		"unavailable": {{Name: "worker-a", Available: true}, {Name: "worker-b", Available: false}},
		"cordoned":    {{Name: "worker-a", Available: true}, {Name: "worker-b", Available: true, Cordoned: true}},
		"full":        {{Name: "worker-a", Available: true}, {Name: "worker-b", Available: true, Capacity: 1}},
		"unknown":     {{Name: "worker-a", Available: true}},
	}
	for name, ws := range cases {
		if got, err := Choose(ws, map[string]int{"worker-b": 1}, "", Hint{HintRequire, "worker-b"}); !errors.Is(err, ErrNoEligibleWorker) {
			t.Errorf("%s: got %q %v, want no eligible worker", name, got, err)
		}
	}
}

func TestAvoidHintExcludesThatWorkerEvenWhenItIsThePreviousOne(t *testing.T) {
	got, err := Choose(workers("worker-a", "worker-b"), map[string]int{}, "worker-a", Hint{HintAvoid, "worker-a"})
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q %v", got, err)
	}
	if _, err = Choose(workers("worker-a"), nil, "worker-a", Hint{HintAvoid, "worker-a"}); !errors.Is(err, ErrNoEligibleWorker) {
		t.Fatalf("avoiding the only worker must leave none: %v", err)
	}
}

func TestAvoidHintKeepsThePreviousPreferenceForOtherWorkers(t *testing.T) {
	got, err := Choose(workers("worker-a", "worker-b", "worker-c"), map[string]int{"worker-b": 5}, "worker-b", Hint{HintAvoid, "worker-a"})
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q %v", got, err)
	}
}

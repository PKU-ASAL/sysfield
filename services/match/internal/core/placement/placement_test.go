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
	got, err := Choose(workers("worker-a", "worker-b", "worker-c"), map[string]int{"worker-a": 2, "worker-b": 1, "worker-c": 3}, "")
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestEqualLoadIsBrokenByNameSoTheChoiceIsStable(t *testing.T) {
	for range 20 {
		got, err := Choose(workers("worker-c", "worker-a", "worker-b"), map[string]int{}, "")
		if err != nil || got != "worker-a" {
			t.Fatalf("got %q, %v", got, err)
		}
	}
}

func TestAnEnvironmentStaysOnItsPreviousWorkerEvenWhenAnotherIsEmptier(t *testing.T) {
	got, err := Choose(workers("worker-a", "worker-b"), map[string]int{"worker-a": 5}, "worker-a")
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
		got, err := Choose(candidates, map[string]int{"worker-a": 1}, "worker-a")
		if err != nil || got != "worker-b" {
			t.Fatalf("%s: got %q, %v", name, got, err)
		}
	}
}

func TestCapacityCountsEnvironmentsAndZeroMeansUnlimited(t *testing.T) {
	limited := []Worker{{Name: "worker-a", Available: true, Capacity: 2}, {Name: "worker-b", Available: true}}
	got, err := Choose(limited, map[string]int{"worker-a": 2, "worker-b": 40}, "")
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q, %v", got, err)
	}
	got, err = Choose(limited, map[string]int{"worker-a": 1, "worker-b": 40}, "")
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
		got, err := Choose(candidates, map[string]int{"worker-a": 1}, "")
		if !errors.Is(err, ErrNoEligibleWorker) || got != "" {
			t.Fatalf("%s: got %q, %v", name, got, err)
		}
	}
}

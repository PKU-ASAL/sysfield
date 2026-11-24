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

func room(cpuLeft, cpuTotal, memLeft, memTotal int64) *Room {
	return &Room{CPUMillis: cpuLeft, TotalCPUMillis: cpuTotal, MemoryBytes: memLeft, TotalMemoryBytes: memTotal}
}

func TestTheWorkerWithTheMostRoomLeftIsChosenNotTheOneWithTheFewestEnvironments(t *testing.T) {
	candidates := []Worker{
		{Name: "worker-a", Available: true, Room: room(500, 8000, 1<<30, 8<<30)},
		{Name: "worker-b", Available: true, Room: room(6000, 8000, 6<<30, 8<<30)},
	}
	// worker-a holds fewer environments, but they were heavy: it has almost nothing left.
	got, err := Choose(candidates, map[string]int{"worker-a": 1, "worker-b": 3}, "", Hint{})
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestRoomIsJudgedByTheScarcerOfCPUAndMemory(t *testing.T) {
	candidates := []Worker{
		{Name: "worker-a", Available: true, Room: room(7000, 8000, 1<<30, 8<<30)}, // plenty of CPU, memory nearly gone
		{Name: "worker-b", Available: true, Room: room(4000, 8000, 4<<30, 8<<30)},
	}
	got, err := Choose(candidates, nil, "", Hint{})
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestAWorkerWithNoRoomLeftIsNotEligibleEvenWhenItIsTheOnlyOneAndEvenIfItIsThePreviousOne(t *testing.T) {
	for name, tc := range map[string]struct {
		workers  []Worker
		previous string
	}{
		"no cpu":       {[]Worker{{Name: "worker-a", Available: true, Room: room(0, 8000, 4<<30, 8<<30)}}, ""},
		"no memory":    {[]Worker{{Name: "worker-a", Available: true, Room: room(4000, 8000, 0, 8<<30)}}, ""},
		"previous too": {[]Worker{{Name: "worker-a", Available: true, Room: room(0, 8000, 4<<30, 8<<30)}}, "worker-a"},
	} {
		if got, err := Choose(tc.workers, nil, tc.previous, Hint{}); !errors.Is(err, ErrNoEligibleWorker) {
			t.Fatalf("%s: got %q, %v", name, got, err)
		}
	}
	got, err := Choose([]Worker{{Name: "worker-a", Available: true, Room: room(0, 8000, 4<<30, 8<<30)}, {Name: "worker-b", Available: true}}, nil, "worker-a", Hint{})
	if err != nil || got != "worker-b" {
		t.Fatalf("a full previous worker must give way to an unknown one: got %q, %v", got, err)
	}
}

func TestAWorkerWhoseRoomIsUnknownIsNotExcludedButComesAfterOnesKnownToHaveRoom(t *testing.T) {
	candidates := []Worker{
		{Name: "worker-a", Available: true}, // unknown: the runtime could not say
		{Name: "worker-b", Available: true, Room: room(1000, 8000, 1<<30, 8<<30)},
	}
	got, err := Choose(candidates, map[string]int{"worker-b": 9}, "", Hint{})
	if err != nil || got != "worker-b" {
		t.Fatalf("known room first: got %q, %v", got, err)
	}
	got, err = Choose(candidates[:1], nil, "", Hint{})
	if err != nil || got != "worker-a" {
		t.Fatalf("unknown alone is still eligible, admission has the last word: got %q, %v", got, err)
	}
}

func TestWithoutAnyRoomInformationTheChoiceIsExactlyTheOldOne(t *testing.T) {
	got, err := Choose(workers("worker-a", "worker-b", "worker-c"), map[string]int{"worker-a": 2, "worker-b": 1, "worker-c": 3}, "", Hint{})
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestEqualRoomFallsBackToTheFewestEnvironmentsThenName(t *testing.T) {
	same := room(4000, 8000, 4<<30, 8<<30)
	candidates := []Worker{{Name: "worker-b", Available: true, Room: same}, {Name: "worker-a", Available: true, Room: same}, {Name: "worker-c", Available: true, Room: same}}
	got, err := Choose(candidates, map[string]int{"worker-a": 2, "worker-b": 1, "worker-c": 1}, "", Hint{})
	if err != nil || got != "worker-b" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestARequiredWorkerWithNoRoomIsWaitedForNotReplaced(t *testing.T) {
	candidates := []Worker{{Name: "worker-a", Available: true, Room: room(0, 8000, 4<<30, 8<<30)}, {Name: "worker-b", Available: true, Room: room(6000, 8000, 6<<30, 8<<30)}}
	if got, err := Choose(candidates, nil, "", Hint{Mode: HintRequire, Worker: "worker-a"}); !errors.Is(err, ErrNoEligibleWorker) {
		t.Fatalf("got %q, %v", got, err)
	}
}

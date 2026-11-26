package reset

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

type admitRecorder struct {
	RequestStore
	got   []Placement
	calls int
}

func (a *admitRecorder) Admit(_ context.Context, _, _, _ string, _ identity.Principal, p Placement) (Request, error) {
	a.calls++
	a.got = append(a.got, p)
	return Request{ID: "r"}, nil
}

func names(list ...string) func(context.Context) []string {
	return func(context.Context) []string { return list }
}

func TestAPlacementRequestMustNameARegisteredWorkerAndAKnownMode(t *testing.T) {
	store := &admitRecorder{}
	u := New(store, ClockFunc(time.Now), time.Minute).WithWorkers(names("worker-a", "worker-b"))
	for name, p := range map[string]Placement{
		"unknown worker": {Mode: PlacementRequire, Worker: "worker-z"},
		"unknown mode":   {Mode: "prefer", Worker: "worker-a"},
		"no worker":      {Mode: PlacementAvoid},
		"no mode":        {Worker: "worker-a"},
	} {
		if _, err := u.Submit(t.Context(), identity.Principal{}, "a", "k", "why", p); !errors.Is(err, ErrPlacementInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if store.calls != 0 {
		t.Fatalf("an invalid request must never reach the store (%d calls)", store.calls)
	}
	for _, p := range []Placement{{}, {Mode: PlacementRequire, Worker: "worker-b"}, {Mode: PlacementAvoid, Worker: "worker-a"}} {
		if _, err := u.Submit(t.Context(), identity.Principal{}, "a", "k", "why", p); err != nil {
			t.Errorf("%+v: %v", p, err)
		}
	}
	if store.calls != 3 || store.got[0] != (Placement{}) {
		t.Fatalf("calls=%d got=%+v", store.calls, store.got)
	}
}

func TestWithoutAWorkerSourceAPlacementRequestIsRefused(t *testing.T) {
	store := &admitRecorder{}
	u := New(store, ClockFunc(time.Now), time.Minute)
	if _, err := u.Submit(t.Context(), identity.Principal{}, "a", "k", "why", Placement{Mode: PlacementAvoid, Worker: "worker-a"}); !errors.Is(err, ErrPlacementInvalid) {
		t.Fatalf("%v", err)
	}
	if _, err := u.Submit(t.Context(), identity.Principal{}, "a", "k", "why", Placement{}); err != nil {
		t.Fatalf("a plain reset must not need a worker source: %v", err)
	}
}

type residueRecorder struct {
	target   string
	targetEr error
	acked    []ResidueEvidence
	// What the release history says; the zero value is a release that is still being retried normally.
	stuck        bool
	stuckSummary string
	stuckEr      error
	stuckAsked   int
}

func (r *residueRecorder) ResidueTarget(context.Context, string, int, identity.Principal) (string, error) {
	return r.target, r.targetEr
}
func (r *residueRecorder) ReleaseStuck(context.Context, string, int) (string, bool, error) {
	r.stuckAsked++
	return r.stuckSummary, r.stuck, r.stuckEr
}
func (r *residueRecorder) AcknowledgeResidue(_ context.Context, _ string, _ int, _ identity.Principal, _ string, e ResidueEvidence) error {
	r.acked = append(r.acked, e)
	return nil
}

func TestResidueIsAcknowledgedOnlyForAWorkerThatIsNotAnswering(t *testing.T) {
	rec := &residueRecorder{target: "worker-b"}
	u := New(&admitRecorder{}, ClockFunc(time.Now), time.Minute)
	if err := u.AcknowledgeResidue(t.Context(), identity.Principal{}, "a", 0, "why"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("not configured: %v", err)
	}
	status := func(string) func(context.Context, string) (string, bool) {
		return func(_ context.Context, worker string) (string, bool) { return "probe of " + worker, false }
	}
	answering := func(context.Context, string) (string, bool) { return "answers", true }
	u.WithResidue(rec, answering)
	if err := u.AcknowledgeResidue(t.Context(), identity.Principal{}, "a", 0, "why"); !errors.Is(err, ErrWorkerAnswering) {
		t.Fatalf("a worker that still answers must be cleaned up normally: %v", err)
	}
	if len(rec.acked) != 0 {
		t.Fatal("nothing may be recorded for an answering worker")
	}
	u.WithResidue(rec, status("")) // not answering
	if err := u.AcknowledgeResidue(t.Context(), identity.Principal{}, "a", 0, "why"); err != nil {
		t.Fatal(err)
	}
	if len(rec.acked) != 1 || rec.acked[0] != (ResidueEvidence{Worker: "worker-b", Probe: "probe of worker-b"}) {
		t.Fatalf("the observation is stored as the evidence: %+v", rec.acked)
	}
	rec.targetEr = ErrResidueNotNeeded
	if err := u.AcknowledgeResidue(t.Context(), identity.Principal{}, "a", 0, "why"); !errors.Is(err, ErrResidueNotNeeded) || len(rec.acked) != 1 {
		t.Fatalf("a refused target stops everything: %v", err)
	}
}

// A worker that answers is normally cleaned up, not written off. The exception is a release the runtime has refused
// to guess about again and again: it will not get better by waiting, and the team behind it is blocked.
func TestResidueIsAcknowledgedForAnAnsweringWorkerOnlyWhenTheReleaseNeedsAnOperator(t *testing.T) {
	answering := func(context.Context, string) (string, bool) { return "worker answers as a runtime", true }
	ask := func(rec *residueRecorder) error {
		u := New(&admitRecorder{}, ClockFunc(time.Now), time.Minute).WithResidue(rec, answering)
		return u.AcknowledgeResidue(t.Context(), identity.Principal{}, "a", 0, "why")
	}

	t.Run("a release still being retried is refused", func(t *testing.T) {
		rec := &residueRecorder{target: "worker-b"}
		if err := ask(rec); !errors.Is(err, ErrWorkerAnswering) {
			t.Fatalf("a healthy worker with a normal release must be cleaned up normally: %v", err)
		}
		if len(rec.acked) != 0 {
			t.Fatal("nothing may be recorded")
		}
	})

	t.Run("a release that needs an operator is acknowledged with both facts as evidence", func(t *testing.T) {
		rec := &residueRecorder{target: "worker-b", stuck: true,
			stuckSummary: "release needs an operator: the last 7 suspend attempts all ended needs_operator (state_conflict) and none succeeded"}
		if err := ask(rec); err != nil {
			t.Fatalf("a release the runtime keeps refusing is exactly what the administrator must be able to write off: %v", err)
		}
		if len(rec.acked) != 1 || rec.acked[0].Worker != "worker-b" {
			t.Fatalf("one acknowledgement for the worker that holds the generation: %+v", rec.acked)
		}
		probe := rec.acked[0].Probe
		for _, want := range []string{"worker answers as a runtime", "state_conflict", "needs_operator"} {
			if !strings.Contains(probe, want) {
				t.Errorf("the evidence must say the worker was healthy and why the release is stuck; %q is missing from %q", want, probe)
			}
		}
	})

	t.Run("a failure to read the release history stops everything", func(t *testing.T) {
		rec := &residueRecorder{target: "worker-b", stuck: true, stuckEr: errors.New("database unavailable")}
		if err := ask(rec); err == nil || errors.Is(err, ErrWorkerAnswering) {
			t.Fatalf("an unreadable history is neither permission nor a refusal on the merits: %v", err)
		}
		if len(rec.acked) != 0 {
			t.Fatal("nothing may be recorded when the history could not be read")
		}
	})

	t.Run("a worker that does not answer needs no history", func(t *testing.T) {
		rec := &residueRecorder{target: "worker-b"}
		silent := func(_ context.Context, worker string) (string, bool) { return "probe of " + worker, false }
		u := New(&admitRecorder{}, ClockFunc(time.Now), time.Minute).WithResidue(rec, silent)
		if err := u.AcknowledgeResidue(t.Context(), identity.Principal{}, "a", 0, "why"); err != nil {
			t.Fatal(err)
		}
		if rec.stuckAsked != 0 {
			t.Fatal("the existing rule already allows it; the release history is not consulted")
		}
		if len(rec.acked) != 1 || rec.acked[0].Probe != "probe of worker-b" {
			t.Fatalf("the evidence stays exactly what the probe saw: %+v", rec.acked)
		}
	})
}

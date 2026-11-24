package reset

import (
	"context"
	"errors"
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
}

func (r *residueRecorder) ResidueTarget(context.Context, string, int, identity.Principal) (string, error) {
	return r.target, r.targetEr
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

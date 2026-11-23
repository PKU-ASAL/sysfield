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

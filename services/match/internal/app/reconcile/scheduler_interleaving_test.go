package reconcile_test

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"sync"
	"testing"
	"time"
)

type readScopeKey struct{}
type scopeReader struct {
	*fakeAssignmentStore
	calls   int
	outside bool
}

func (s *scopeReader) LoadActive(ctx context.Context) ([]reconcile.AssignmentRecord, error) {
	s.calls++
	if s.calls > 1 && ctx.Value(readScopeKey{}) != true {
		s.outside = true
	}
	return s.fakeAssignmentStore.LoadActive(ctx)
}
func (s *scopeReader) LoadCandidate(ctx context.Context, id string) (reconcile.AssignmentRecord, bool, error) {
	s.calls++
	if ctx.Value(readScopeKey{}) != true {
		s.outside = true
	}
	return s.fakeAssignmentStore.LoadCandidate(ctx, id)
}
func TestCandidateRereadOccursInsideScope(t *testing.T) {
	a := testAssignment("a", 0, loopNow.Add(time.Hour))
	ready := campaign.OutcomeReady
	a.Outcome = &ready
	store := &scopeReader{fakeAssignmentStore: newFakeAssignmentStore(reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen})}
	box := newFakeSysbox()
	scope := coordination.Func(func(ctx context.Context, _ string, fn func(context.Context) error) error {
		return fn(context.WithValue(ctx, readScopeKey{}, true))
	})
	_, err := newTestLoop(store, box, &fakeEventAppender{}, newFakeClock(loopNow), nil).CoordinateResources(resourceScope{scope}).RunRound(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if store.calls < 2 || store.outside {
		t.Fatalf("fresh read escaped scope: calls=%d outside=%v", store.calls, store.outside)
	}
}
func TestAdmissionCancellationIsReported(t *testing.T) {
	a := testAssignment("a", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen})
	box := newFakeSysbox()
	scope := coordination.Func(func(context.Context, string, func(context.Context) error) error { return context.Canceled })
	report, err := newTestLoop(store, box, &fakeEventAppender{}, newFakeClock(loopNow), nil).CoordinateResources(resourceScope{scope}).RunRound(context.Background())
	if !errors.Is(err, context.Canceled) || report.Considered != 1 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	if len(box.applyCalls) > 0 {
		t.Fatal("cancelled work applied")
	}
}

type slowTeamObserver struct {
	*fakeSysbox
	slowNames map[string]bool
	fast      chan struct{}
	release   chan struct{}
	once      sync.Once
}

func (s *slowTeamObserver) Observe(ctx context.Context, name string) (*campaign.TopologyStatus, error) {
	if s.slowNames[name] {
		select {
		case <-s.release:
			return nil, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	s.once.Do(func() { close(s.fast) })
	return nil, nil
}
func TestSameTeamQueueCannotOccupyAllWorkers(t *testing.T) {
	records := []reconcile.AssignmentRecord{}
	slow := map[string]bool{}
	for _, id := range []string{"a1", "a2", "b"} {
		a := testAssignment(id, 0, loopNow.Add(time.Hour))
		a.TeamID = "slow"
		if id == "b" {
			a.TeamID = "fast"
		} else {
			slow[topologyNameFor(t, a)] = true
		}
		ready := campaign.OutcomeReady
		a.Outcome = &ready
		records = append(records, reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen})
	}
	box := &slowTeamObserver{fakeSysbox: newFakeSysbox(), slowNames: slow, fast: make(chan struct{}), release: make(chan struct{})}
	loop := newTestLoop(newFakeAssignmentStore(records...), box, &fakeEventAppender{}, newFakeClock(loopNow), nil).CoordinateResources(coordination.NewResources()).WithWorkers(2).WithStepTimeout(5 * time.Second)
	done := make(chan error, 1)
	go func() { _, err := loop.RunRound(context.Background()); done <- err }()
	select {
	case <-box.fast:
	case <-time.After(2 * time.Second):
		t.Fatal("same-team waiters occupied both workers")
	}
	close(box.release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("step deadline not reported: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("bounded steps did not release workers")
	}
}
func TestResourceModeRequiresDurableApplyPorts(t *testing.T) {
	a := testAssignment("a", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen})
	box := newFakeSysbox()
	loop := reconcile.NewLoop(store, box, newFakeClock(loopNow), nil).CoordinateResources(coordination.NewResources())
	for range 2 {
		_, err := loop.RunRound(context.Background())
		if err == nil {
			t.Fatalf("unconfirmed apply not blocked: %v", err)
		}
	}
	if len(box.applyCalls) != 0 {
		t.Fatalf("unsafe apply calls=%d", len(box.applyCalls))
	}
}

func TestStepDeadlineReleasesWorkerAndReportsTimeout(t *testing.T) {
	a := testAssignment("a", 0, loopNow.Add(time.Hour))
	name := topologyNameFor(t, a)
	box := &slowTeamObserver{fakeSysbox: newFakeSysbox(), slowNames: map[string]bool{name: true}, fast: make(chan struct{})}
	loop := newTestLoop(newFakeAssignmentStore(reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen}), box, &fakeEventAppender{}, newFakeClock(loopNow), nil).CoordinateResources(coordination.NewResources()).WithStepTimeout(150 * time.Millisecond)
	done := make(chan error, 1)
	go func() { _, err := loop.RunRound(context.Background()); done <- err }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("missing deadline: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("deadline did not release worker")
	}
}

type resourceScope struct{ coordination.Coordinator }

func (s resourceScope) RunParticipants(ctx context.Context, k coordination.ParticipantScope, fn func(context.Context) error) error {
	return s.Run(ctx, participantScopeKey(k.CampaignID, k.TeamIDs[0]), fn)
}
func (s resourceScope) RunCampaign(ctx context.Context, id string, fn func(context.Context) error) error {
	return s.Run(ctx, id, fn)
}

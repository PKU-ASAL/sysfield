package reconcile_test

import (
	"context"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// baselineGate exposes attempted acquisition before blocking, so the experiment
// orders contenders without assuming that a goroutine ran after a sleep.
type baselineGate struct {
	sync.Mutex
	attempts chan struct{}
}

func (g *baselineGate) Lock() { g.attempts <- struct{}{}; g.Mutex.Lock() }

type baselineRuntime struct {
	*fakeSysbox
	slowName string
	started  chan struct{}
	release  chan struct{}
	elapsed  chan time.Duration
}

func (s *baselineRuntime) Destroy(ctx context.Context, name string) error {
	if name != s.slowName {
		return s.fakeSysbox.Destroy(ctx, name)
	}
	start := time.Now()
	close(s.started)
	select {
	case <-s.release:
	case <-ctx.Done():
		return ctx.Err()
	}
	err := s.fakeSysbox.Destroy(ctx, name)
	s.elapsed <- time.Since(start)
	return err
}

type isolationBaseline struct {
	loop    *reconcile.Loop
	gate    *baselineGate
	runtime *baselineRuntime
	store   *fakeAssignmentStore
	otherID string
}

func newIsolationBaseline(tb testing.TB, teams int) isolationBaseline {
	tb.Helper()
	box := &baselineRuntime{fakeSysbox: newFakeSysbox(), started: make(chan struct{}), release: make(chan struct{}), elapsed: make(chan time.Duration, 1)}
	records := make([]reconcile.AssignmentRecord, teams)
	for i := range teams {
		a := testAssignment(fmt.Sprintf("assignment-%03d", i), 0, loopNow.Add(time.Hour))
		a.TeamID = fmt.Sprintf("team%d", i)
		name, err := campaign.DeriveTopologyName(a.CampaignID, a.TeamID, a.ScenarioRevisionID, a.Generation)
		require.NoError(tb, err)
		status := campaign.TopologyStatus{Name: name, Phase: campaign.PhaseConverging}
		if i == 0 {
			a.Active = false
			box.slowName = name
			status.Phase = campaign.PhaseReady
		}
		box.setStatus(name, status)
		records[i] = reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen, SuspendPending: i == 0}
	}
	store := newFakeAssignmentStore(records...)
	gate := &baselineGate{attempts: make(chan struct{}, 16)}
	loop := reconcile.NewLoop(store, box, box, &fakeEventAppender{}, newFakeClock(loopNow), nil).Coordinate(gate)
	return isolationBaseline{loop, gate, box, store, records[teams-1].Assignment.ID}
}

// This opt-in experiment documents the current global gate, not a permanent
// requirement that unrelated teams block each other. After the resource-level
// change, replace its gate wiring and compare the observation; do not preserve
// global serialization just to retain this baseline.
func TestGlobalGateIsolationBaseline(t *testing.T) {
	if os.Getenv("CYBERFIELD_RUN_ISOLATION_BASELINE") != "1" {
		t.Skip("opt-in synthetic baseline; set CYBERFIELD_RUN_ISOLATION_BASELINE=1")
	}
	fixture := newIsolationBaseline(t, 2)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	roundDone := make(chan error, 1)
	go func() { _, err := fixture.loop.RunRound(ctx); roundDone <- err }()
	select {
	case <-fixture.runtime.started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	<-fixture.gate.attempts // the round owns the global gate
	operationDone := make(chan time.Duration, 1)
	go func() {
		start := time.Now()
		fixture.gate.Lock()
		_ = fixture.store.get(fixture.otherID)
		fixture.gate.Unlock()
		operationDone <- time.Since(start)
	}()
	<-fixture.gate.attempts // the unrelated team's operation reached Lock
	blocked := false
	select {
	case <-operationDone:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	default:
		blocked = true
	}
	close(fixture.runtime.release)
	require.NoError(t, <-roundDone)
	if blocked {
		t.Logf("synthetic baseline: unrelated team blocked behind slow Destroy; gate wait plus trivial read=%s", <-operationDone)
	} else {
		t.Log("unrelated team completed before slow Destroy release")
	}
	require.Equal(t, 1, len(fixture.runtime.destroyCalls))
	require.False(t, fixture.store.get("assignment-000").SuspendPending)
}

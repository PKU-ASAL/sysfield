package reconcile_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// A→B→A can reactivate before the accepted destroy finishes. The durable
// teardown marker must win over both old ready observations and active=true.
func TestReactivatedAssignmentFinishesPendingTeardownBeforeApply(t *testing.T) {
	a := testAssignment("a", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen, Version: 1, SuspendPending: true})
	sysbox := newFakeSysbox()
	name := topologyNameFor(t, a)
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseReady, Conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}}})
	sysbox.destroyPhase = campaign.PhaseConverging
	loop := reconcile.NewLoop(store, sysbox, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil)
	_, err := loop.RunRound(t.Context())
	require.NoError(t, err)
	require.Empty(t, sysbox.applyCalls)
	require.Empty(t, sysbox.deleteCalls)
	require.Nil(t, store.records[a.ID].Assignment.Outcome, "old ready status cannot complete a reactivation")
	require.True(t, store.records[a.ID].SuspendPending)
	// Simulate controller restart and completion of the external destroy.
	sysbox.destroyPhase = ""
	loop = reconcile.NewLoop(store, sysbox, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil)
	_, err = loop.RunRound(t.Context())
	require.NoError(t, err)
	require.False(t, store.records[a.ID].SuspendPending)
	require.Equal(t, []string{name}, sysbox.deleteCalls)
	_, err = loop.RunRound(t.Context())
	require.NoError(t, err)
	require.Len(t, sysbox.applyCalls, 1)
	require.Zero(t, store.records[a.ID].Assignment.Generation)
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseReady, Conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}}})
	_, err = loop.RunRound(t.Context())
	require.NoError(t, err)
	require.Equal(t, campaign.OutcomeReady, *store.records[a.ID].Assignment.Outcome)
	require.Len(t, sysbox.deleteCalls, 1, "no delayed deletion may follow recreation")

}

func TestPendingTeardownRetriedAfterDeleteFailure(t *testing.T) {
	a := testAssignment("a", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen, SuspendPending: true})
	sysbox := newFakeSysbox()
	name := topologyNameFor(t, a)
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseReady, Conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}}})
	sysbox.deleteErr = errors.New("delete failed")
	loop := reconcile.NewLoop(store, sysbox, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil)
	_, err := loop.RunRound(t.Context())
	require.Error(t, err)
	require.True(t, store.records[a.ID].SuspendPending)
	require.Empty(t, sysbox.applyCalls)
	sysbox.deleteErr = nil
	_, err = loop.RunRound(t.Context())
	require.NoError(t, err)
	require.False(t, store.records[a.ID].SuspendPending)
}

type blockingDestroy struct {
	*fakeSysbox
	started, release chan struct{}
}

func (s *blockingDestroy) Destroy(ctx context.Context, name string) error {
	close(s.started)
	select {
	case <-s.release:
		return s.fakeSysbox.Destroy(ctx, name)
	case <-ctx.Done():
		return ctx.Err()
	}
}
func TestRoundCoordinatesSnapshotAndTeardownWithActivation(t *testing.T) {
	a := testAssignment("a", 0, loopNow.Add(time.Hour))
	a.Active = false
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen, SuspendPending: true})
	box := &blockingDestroy{fakeSysbox: newFakeSysbox(), started: make(chan struct{}), release: make(chan struct{})}
	box.setStatus(topologyNameFor(t, a), campaign.TopologyStatus{Phase: campaign.PhaseReady, Conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}}})
	gate := &sync.Mutex{}
	loop := reconcile.NewLoop(store, box, box, &fakeEventAppender{}, newFakeClock(loopNow), nil).Coordinate(gate)
	done := make(chan error, 1)
	go func() { _, err := loop.RunRound(t.Context()); done <- err }()
	<-box.started
	require.False(t, gate.TryLock(), "activation must not interleave a loaded record and external teardown")
	close(box.release)
	require.NoError(t, <-done)
	require.True(t, gate.TryLock())
	gate.Unlock()
}

func TestNeverCreatedSuspendedAssignmentCompletesWithoutApplying(t *testing.T) {
	a := testAssignment("a", 0, loopNow.Add(time.Hour))
	a.Active = false
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen, SuspendPending: true})
	sysbox := newFakeSysbox()
	loop := reconcile.NewLoop(store, sysbox, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil)
	for range 2 {
		_, err := loop.RunRound(t.Context())
		require.NoError(t, err)
	}
	require.False(t, store.records[a.ID].SuspendPending)
	require.Empty(t, sysbox.applyCalls)
	require.Empty(t, sysbox.destroyCalls)
}

package reconcile_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// TestTerminalReadyCommitSurvivesACancelledLoopContext is property 3: a
// terminal outcome must still be persisted even though the loop's own
// context is already cancelled by the time the commit happens. cancelSensitiveStore
// and cancelSensitiveEvents fail their calls outright when handed a context
// whose Err() is non-nil, so this test only passes if the loop detaches the
// commit and its event from ctx via context.WithoutCancel before calling them.
func TestTerminalReadyCommitSurvivesACancelledLoopContext(t *testing.T) {
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	inner := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
	})
	store := &cancelSensitiveStore{fakeAssignmentStore: inner}
	sysbox := newFakeSysbox()
	name := topologyNameFor(t, assignment)
	sysbox.setStatus(name, campaign.TopologyStatus{
		Name: name, Phase: campaign.PhaseReady,
		Conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}},
	})
	events := &cancelSensitiveEvents{fakeEventAppender: &fakeEventAppender{}}
	loop := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sysbox.onObserve = cancel

	report, err := loop.RunRound(ctx)
	require.NoError(t, err, "a cancelled request context must not stop the terminal commit from landing")
	require.Equal(t, 1, report.Considered)

	record := inner.get("assign-1")
	require.NotNil(t, record.Assignment.Outcome)
	require.Equal(t, campaign.OutcomeReady, *record.Assignment.Outcome)

	found := false
	for _, event := range append(store.allEvents(), events.all()...) {
		if event.ToPhase == "ready" {
			found = true
		}
	}
	require.True(t, found, "the ready event must have been appended despite the cancelled context")
}

// TestTerminalFailedCommitSurvivesACancelledLoopContext mirrors the ready
// case for the failure path, which additionally must carry a conditions
// snapshot (property 4) even under cancellation.
func TestTerminalFailedCommitSurvivesACancelledLoopContext(t *testing.T) {
	assignment := testAssignment("assign-1", 0, loopNow.Add(-time.Minute)) // deadline already passed
	inner := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
	})
	store := &cancelSensitiveStore{fakeAssignmentStore: inner}
	sysbox := newFakeSysbox()
	name := topologyNameFor(t, assignment)
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseConverging})
	events := &cancelSensitiveEvents{fakeEventAppender: &fakeEventAppender{}}
	loop := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sysbox.onObserve = cancel

	report, err := loop.RunRound(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, report.Considered)

	record := inner.get("assign-1")
	require.NotNil(t, record.Assignment.Outcome)
	require.Equal(t, campaign.OutcomeFailed, *record.Assignment.Outcome)
	require.Equal(t, campaign.FailureTimeout, record.Assignment.FailureClass)

	var failureEvent *reconcile.Event
	for _, event := range append(store.allEvents(), events.all()...) {
		event := event
		if event.ToPhase == "failed" {
			failureEvent = &event
		}
	}
	require.NotNil(t, failureEvent)
	// Property 4: the fields sysfield itself writes are never blank. The
	// observed topology here reports no conditions of its own, which is
	// recorded honestly rather than dressed up with an invented one.
	require.NotEmpty(t, failureEvent.Reason, "property 4: a failure event must name its class")
	require.NotEmpty(t, failureEvent.Message, "property 4: a failure event must say why")
	require.True(t, failureEvent.Observed)
	require.Empty(t, failureEvent.Conditions)
}

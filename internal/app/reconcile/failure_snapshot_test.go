package reconcile_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// TestFailureEventsAlwaysCarryAConditionsSnapshot is property 4 end to end:
// every route to ActionCommitFailed must produce an Event built by
// NewFailureEvent with a non-empty Conditions snapshot. The interesting case
// is a timeout with no topology ever observed at all (Observed == nil in
// campaign.Decide's terms) — there is no sysbox-reported snapshot to reuse,
// so the loop must still not call NewFailureEvent with an empty slice.
func TestFailureEventsAlwaysCarryAConditionsSnapshot(t *testing.T) {
	for name, setup := range map[string]struct {
		observed      *campaign.TopologyStatus
		wantClass     campaign.FailureClass
		wantSubstring string
	}{
		"timeout with a topology that was never observed": {
			observed:      nil,
			wantClass:     campaign.FailureTimeout,
			wantSubstring: "",
		},
		"timeout with a converging topology reporting conditions": {
			observed: &campaign.TopologyStatus{
				Phase: campaign.PhaseConverging,
				Conditions: []campaign.Condition{
					{Type: campaign.ConditionApplied, Status: campaign.ConditionTrue},
					{Type: campaign.ConditionProvisioned, Status: campaign.ConditionUnknown},
				},
			},
			wantClass: campaign.FailureTimeout,
		},
		"assertion failure carries the author's condition": {
			observed: &campaign.TopologyStatus{
				Phase: campaign.PhaseConverging,
				Conditions: []campaign.Condition{
					{Type: campaign.ConditionAsserted, Status: campaign.ConditionFalse, Message: "赛题断言失败"},
				},
			},
			wantClass:     campaign.FailureAssertionFailed,
			wantSubstring: "赛题断言失败",
		},
	} {
		t.Run(name, func(t *testing.T) {
			deadline := loopNow.Add(-time.Minute)
			if setup.wantClass == campaign.FailureAssertionFailed {
				// Assertion failures win regardless of the deadline; keep it
				// in the future so only the assertion path can fire.
				deadline = loopNow.Add(time.Hour)
			}
			assignment := testAssignment("assign-1", 0, deadline)
			store := newFakeAssignmentStore(reconcile.AssignmentRecord{
				Assignment: assignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
			})
			sysbox := newFakeSysbox()
			if setup.observed != nil {
				status := *setup.observed
				status.Name = topologyNameFor(t, assignment)
				sysbox.setStatus(status.Name, status)
			}
			events := &fakeEventAppender{}
			loop := reconcile.NewLoop(store, sysbox, sysbox, events, newFakeClock(loopNow))

			report, err := loop.RunRound(context.Background())
			require.NoError(t, err)
			require.Equal(t, 1, report.Considered)

			var failureEvent *reconcile.Event
			for _, event := range events.all() {
				event := event
				if event.ToPhase == "failed" {
					failureEvent = &event
				}
			}
			require.NotNil(t, failureEvent, "a failed event must have been appended")
			require.Equal(t, string(setup.wantClass), failureEvent.Reason)
			require.NotEmpty(t, failureEvent.Conditions)
			if setup.wantSubstring != "" {
				require.Equal(t, setup.wantSubstring, failureEvent.Message)
			}

			record := store.get("assign-1")
			require.Equal(t, setup.wantClass, record.Assignment.FailureClass)
		})
	}
}

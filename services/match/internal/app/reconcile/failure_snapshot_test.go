package reconcile_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// TestFailureEventsAlwaysCarryAConditionsSnapshot is property 4 end to end:
// every route to ActionCommitFailed must produce an Event built by
// NewFailureEvent that says something about what was observed. The interesting
// case is a timeout with no topology ever observed at all (Observed == nil in
// campaign.Decide's terms): there is no sysbox-reported snapshot to reuse, and
// the loop must record that absence as a fact (Observed=false, no conditions)
// rather than inventing a condition sysbox never reported. The ledger is
// append-only, so a fabricated row could never be disentangled later.
func TestFailureEventsAlwaysCarryAConditionsSnapshot(t *testing.T) {
	for name, setup := range map[string]struct {
		observed      *campaign.TopologyStatus
		wantClass     campaign.FailureClass
		wantSubstring string
		wantObserved  bool
	}{
		"timeout with a topology that was never observed": {
			observed:      nil,
			wantClass:     campaign.FailureTimeout,
			wantSubstring: "",
			wantObserved:  false,
		},
		"timeout with a converging topology reporting conditions": {
			observed: &campaign.TopologyStatus{
				Phase: campaign.PhaseConverging,
				Conditions: []campaign.Condition{
					{Type: campaign.ConditionApplied, Status: campaign.ConditionTrue},
					{Type: campaign.ConditionProvisioned, Status: campaign.ConditionUnknown},
				},
			},
			wantClass:    campaign.FailureTimeout,
			wantObserved: true,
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
			wantObserved:  true,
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
			loop := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)

			report, err := loop.RunRound(context.Background())
			require.NoError(t, err)
			require.Equal(t, 1, report.Considered)

			var failureEvent *reconcile.Event
			for _, event := range append(store.allEvents(), events.all()...) {
				event := event
				if event.ToPhase == "failed" {
					failureEvent = &event
				}
			}
			require.NotNil(t, failureEvent, "a failed event must have been appended")
			require.Equal(t, string(setup.wantClass), failureEvent.Reason)

			// Conditions is non-empty exactly when a topology was observed; the
			// two never disagree, which is what NewFailureEvent enforces.
			require.Equal(t, setup.wantObserved, failureEvent.Observed)
			if setup.wantObserved {
				require.NotEmpty(t, failureEvent.Conditions,
					"an observed failure must carry sysbox's own conditions")
				require.Equal(t, setup.observed.Conditions, failureEvent.Conditions)
			} else {
				require.Empty(t, failureEvent.Conditions,
					"an unobserved failure must not invent conditions sysbox never reported")
			}
			if setup.wantSubstring != "" {
				require.Equal(t, setup.wantSubstring, failureEvent.Message)
			}

			record := store.get("assign-1")
			require.Equal(t, setup.wantClass, record.Assignment.FailureClass)
		})
	}
}

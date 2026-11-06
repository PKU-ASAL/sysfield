package campaign_test

import (
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// A converging topology — including the first Apply before any state is
// committed, and a remote placement sysbox has not observed locally — is work
// in progress. It must never spend rebuild budget or create a second
// generation while the deadline still has room.
func TestConvergingTopologyWaitsWithoutSpendingRebuildBudget(t *testing.T) {
	for _, generation := range []int{0, 2, 5} {
		a := pendingAssignment()
		a.Generation = generation
		input := campaign.DecisionInput{
			Assignment: a, CampaignState: campaign.StateOpen, RebuildBudget: 2,
			Now:      reconcileNow,
			Observed: &campaign.TopologyStatus{Phase: campaign.PhaseConverging},
		}
		for i := 0; i < 5; i++ {
			input.Now = reconcileNow.Add(time.Duration(i) * time.Second)
			require.Equal(t, campaign.ActionWait, campaign.Decide(input).Kind)
		}
		input.Observed.Phase = campaign.PhaseReady
		input.Observed.Conditions = []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}}
		require.Equal(t, campaign.ActionCommitReady, campaign.Decide(input).Kind)
	}
}

func TestConvergingTopologyStillTimesOut(t *testing.T) {
	input := campaign.DecisionInput{
		Assignment: pendingAssignment(), CampaignState: campaign.StateOpen, RebuildBudget: 2,
		Now:      afterNow,
		Observed: &campaign.TopologyStatus{Phase: campaign.PhaseConverging},
	}
	action := campaign.Decide(input)
	require.Equal(t, campaign.ActionCommitFailed, action.Kind)
	require.Equal(t, campaign.FailureTimeout, action.FailureClass)
}

// PhaseUnknown is not absence: sysbox has a durable placement or an equivalent
// fact but no local resource evidence. Creating or rebuilding underneath it
// would race the owner, so the reconciler waits for the deadline.
func TestUnknownPhaseWaits(t *testing.T) {
	input := campaign.DecisionInput{
		Assignment: pendingAssignment(), CampaignState: campaign.StateOpen, RebuildBudget: 2,
		Now:      reconcileNow,
		Observed: &campaign.TopologyStatus{Phase: campaign.PhaseUnknown},
	}
	require.Equal(t, campaign.ActionWait, campaign.Decide(input).Kind)
}

// Failed convergence or a released topology are the only phases that justify a
// rebuild; the budget and the terminal messages are unchanged.
func TestFailedAndDestroyedPhasesRebuild(t *testing.T) {
	for _, phase := range []campaign.Phase{campaign.PhaseFailed, campaign.PhaseDestroyed} {
		input := campaign.DecisionInput{
			Assignment: pendingAssignment(), CampaignState: campaign.StateOpen, RebuildBudget: 2,
			Now:      reconcileNow,
			Observed: &campaign.TopologyStatus{Phase: phase},
		}
		action := campaign.Decide(input)
		require.Equal(t, campaign.ActionRebuild, action.Kind, "phase %s", phase)
		require.Equal(t, 1, action.NextGeneration)

		input.Assignment.Generation = 2
		exhausted := campaign.Decide(input)
		require.Equal(t, campaign.ActionCommitFailed, exhausted.Kind)
		require.Equal(t, campaign.FailureRebuildExhausted, exhausted.FailureClass)
		if phase == campaign.PhaseDestroyed {
			require.Contains(t, exhausted.FailureMessage, "destroyed")
		} else {
			require.Contains(t, exhausted.FailureMessage, "converge failed")
		}
	}
}

package campaign_test

import (
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestInitialApplyWaitsForFirstStateWithoutSpendingRebuildBudget(t *testing.T) {
	for _, generation := range []int{0, 2, 5} {
		a := pendingAssignment()
		a.Generation = generation
		input := campaign.DecisionInput{
			Assignment: a, CampaignState: campaign.StateOpen, RebuildBudget: 2,
			WaitForStateDuringConverging: true,
			Now:                          reconcileNow,
			Observed: &campaign.TopologyStatus{
				ArtifactKnown: true, HasHCL: true, HasState: false,
				Phase: campaign.PhaseConverging,
			},
		}
		// Repeated polls before the first state must not create extra generations.
		for i := 0; i < 5; i++ {
			input.Now = reconcileNow.Add(time.Duration(i) * time.Second)
			require.Equal(t, campaign.ActionWait, campaign.Decide(input).Kind)
		}
		input.Observed.HasState = true
		input.Observed.Phase = campaign.PhaseReady
		input.Observed.Conditions = []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}}
		require.Equal(t, campaign.ActionCommitReady, campaign.Decide(input).Kind)
	}
}

// TestInitialApplyWithoutStateWaitsForPlacement covers the default path (no
// WaitForStateDuringConverging flag): a fresh Apply with no committed state
// yet is in progress, not corrupt. Only a durable placement without state is
// damage worth rebuilding; rebuilding here would race the first Apply.
func TestInitialApplyWithoutStateWaitsForPlacement(t *testing.T) {
	input := campaign.DecisionInput{
		Assignment: pendingAssignment(), CampaignState: campaign.StateOpen, RebuildBudget: 2,
		Now:      reconcileNow,
		Observed: &campaign.TopologyStatus{ArtifactKnown: true, HasHCL: true, Phase: campaign.PhaseConverging},
	}
	require.Equal(t, campaign.ActionWait, campaign.Decide(input).Kind)
}

func TestInitialApplyWithoutStateStillTimesOut(t *testing.T) {
	input := campaign.DecisionInput{
		Assignment: pendingAssignment(), CampaignState: campaign.StateOpen, RebuildBudget: 2,
		WaitForStateDuringConverging: true,
		Now:                          afterNow,
		Observed:                     &campaign.TopologyStatus{ArtifactKnown: true, HasHCL: true, Phase: campaign.PhaseConverging},
	}
	action := campaign.Decide(input)
	require.Equal(t, campaign.ActionCommitFailed, action.Kind)
	require.Equal(t, campaign.FailureTimeout, action.FailureClass)
}

func TestPlacedTopologyWithoutStateOutsideInitialApplyStillRebuilds(t *testing.T) {
	// A durable placement with no committed state and no run in flight is the
	// damage signature. has_hcl=false is not: keyed Apply never publishes the
	// pointer, so it must be irrelevant here.
	for _, observed := range []*campaign.TopologyStatus{
		{ArtifactKnown: true, HasHCL: false, HasState: false, PlacementAgentID: "agent-a", Phase: campaign.PhaseConverging},
		{ArtifactKnown: true, HasHCL: true, HasState: false, PlacementAgentID: "agent-a", Phase: campaign.PhaseFailed},
		{ArtifactKnown: true, HasHCL: true, HasState: false, PlacementAgentID: "agent-a", Phase: campaign.PhaseReady},
	} {
		input := campaign.DecisionInput{Assignment: pendingAssignment(), CampaignState: campaign.StateOpen,
			RebuildBudget: 2, Now: reconcileNow, Observed: observed}
		require.Equal(t, campaign.ActionRebuild, campaign.Decide(input).Kind)
	}
}

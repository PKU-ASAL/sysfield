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

func TestInitialApplyWithoutStatePreservesDefaultRebuild(t *testing.T) {
	input := campaign.DecisionInput{
		Assignment: pendingAssignment(), CampaignState: campaign.StateOpen, RebuildBudget: 2,
		Now:      reconcileNow,
		Observed: &campaign.TopologyStatus{ArtifactKnown: true, HasHCL: true, Phase: campaign.PhaseConverging},
	}
	action := campaign.Decide(input)
	require.Equal(t, campaign.ActionRebuild, action.Kind)
	require.Equal(t, 1, action.NextGeneration)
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

func TestMissingArtifactsOutsideInitialApplyStillRebuild(t *testing.T) {
	for _, observed := range []*campaign.TopologyStatus{
		{ArtifactKnown: true, HasHCL: false, Phase: campaign.PhaseConverging},
		{ArtifactKnown: true, HasHCL: true, Phase: campaign.PhaseFailed},
		{ArtifactKnown: true, HasHCL: true, Phase: campaign.PhaseGone},
		{ArtifactKnown: true, HasHCL: true, Phase: campaign.PhaseReady},
	} {
		input := campaign.DecisionInput{Assignment: pendingAssignment(), CampaignState: campaign.StateOpen,
			RebuildBudget: 2, Now: reconcileNow, Observed: observed}
		require.Equal(t, campaign.ActionRebuild, campaign.Decide(input).Kind)
	}
}

package campaign_test

import (
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestCampaignModeFrozenAfterCommit(t *testing.T) {
	require.NoError(t, campaign.ValidateModeChange(campaign.StateDraft, campaign.ModeOffensive, campaign.ModeAdversarial))
	for _, state := range campaign.AllStates() {
		if state == campaign.StateDraft {
			continue
		}
		require.ErrorIs(t, campaign.ValidateModeChange(state, campaign.ModeOffensive, campaign.ModeAdversarial), campaign.ErrFrozenMode)
		require.NoError(t, campaign.ValidateModeChange(state, campaign.ModeOffensive, campaign.ModeOffensive))
	}
	require.Error(t, campaign.ValidateModeChange(campaign.StateDraft, campaign.ModeOffensive, "unknown"))
	require.Error(t, campaign.ValidateModeChange("unknown", campaign.ModeOffensive, campaign.ModeOffensive))
}

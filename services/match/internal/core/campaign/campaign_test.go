package campaign_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

func TestCampaignAllowsOnlyTheDeclaredTransitions(t *testing.T) {
	for name, testCase := range map[string]struct {
		from, to campaign.State
		allowed  bool
	}{
		"draft to committed": {campaign.StateDraft, campaign.StateCommitted, true},
		"committed to open":  {campaign.StateCommitted, campaign.StateOpen, true},
		"open to closed":     {campaign.StateOpen, campaign.StateClosed, true},
		"closed to archived": {campaign.StateClosed, campaign.StateArchived, true},
		"draft to discarded": {campaign.StateDraft, campaign.StateDiscarded, true},
		"open to discarded":  {campaign.StateOpen, campaign.StateDiscarded, true},

		// Skipping commit would leave the expected table unwritten, so the
		// reconciler would have nothing to converge toward.
		"draft to open": {campaign.StateDraft, campaign.StateOpen, false},
		// Closed keeps instances alive for forensics; archiving destroys them.
		// Reopening after archive would silently hand out empty environments.
		"archived to open":       {campaign.StateArchived, campaign.StateOpen, false},
		"discarded to committed": {campaign.StateDiscarded, campaign.StateCommitted, false},
		"closed to open":         {campaign.StateClosed, campaign.StateOpen, false},
		"same state":             {campaign.StateOpen, campaign.StateOpen, false},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, testCase.allowed, testCase.from.CanTransitionTo(testCase.to))
		})
	}
}

func TestTransitionToAdvancesOrRejects(t *testing.T) {
	subject := campaign.Campaign{ID: "spring25", State: campaign.StateDraft}

	require.NoError(t, subject.TransitionTo(campaign.StateCommitted))
	require.Equal(t, campaign.StateCommitted, subject.State)

	err := subject.TransitionTo(campaign.StateDraft)
	require.ErrorIs(t, err, campaign.ErrInvalidTransition)
	require.Equal(t, campaign.StateCommitted, subject.State, "a rejected transition must not mutate state")
}

func TestCampaignHasNoReadinessState(t *testing.T) {
	// Readiness is a projection over assignments, never a stored campaign
	// field. If someone adds StateReady or StatePreparing, the first shadow
	// state machine is back.
	for _, state := range campaign.AllStates() {
		require.NotEqual(t, campaign.State("ready"), state)
		require.NotEqual(t, campaign.State("preparing"), state)
	}
	require.Len(t, campaign.AllStates(), 6)
}

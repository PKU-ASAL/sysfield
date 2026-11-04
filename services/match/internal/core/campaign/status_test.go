package campaign_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

func TestConditionReportsWhetherTheTopologyEvaluatedIt(t *testing.T) {
	status := campaign.TopologyStatus{
		Conditions: []campaign.Condition{
			{Type: campaign.ConditionApplied, Status: campaign.ConditionTrue},
		},
	}

	applied, found := status.Condition(campaign.ConditionApplied)
	require.True(t, found)
	require.Equal(t, campaign.ConditionTrue, applied.Status)

	// A condition the topology never reported is not the same as one it
	// reported as Unknown; the caller must be able to tell them apart.
	_, found = status.Condition(campaign.ConditionAsserted)
	require.False(t, found)
}

func TestIsReadyRequiresAnExplicitTrue(t *testing.T) {
	for name, testCase := range map[string]struct {
		conditions []campaign.Condition
		expected   bool
	}{
		"ready true": {
			conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}},
			expected:   true,
		},
		"ready false": {
			conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionFalse}},
			expected:   false,
		},
		"ready unknown": {
			conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionUnknown}},
			expected:   false,
		},
		"ready absent": {
			conditions: nil,
			expected:   false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			status := campaign.TopologyStatus{Conditions: testCase.conditions}
			require.Equal(t, testCase.expected, status.IsReady())
		})
	}
}

func TestAssertionFailedOnlyOnExplicitFalse(t *testing.T) {
	for name, testCase := range map[string]struct {
		conditions []campaign.Condition
		expected   bool
	}{
		"asserted false": {
			conditions: []campaign.Condition{{Type: campaign.ConditionAsserted, Status: campaign.ConditionFalse}},
			expected:   true,
		},
		// Unknown means the checks have not run yet. Treating it as a failure
		// would fail every assignment during the converging window.
		"asserted unknown": {
			conditions: []campaign.Condition{{Type: campaign.ConditionAsserted, Status: campaign.ConditionUnknown}},
			expected:   false,
		},
		"asserted absent": {
			conditions: nil,
			expected:   false,
		},
	} {
		t.Run(name, func(t *testing.T) {
			status := campaign.TopologyStatus{Conditions: testCase.conditions}
			require.Equal(t, testCase.expected, status.AssertionFailed())
		})
	}
}

func TestAssertionMessageCarriesTheScenarioAuthorText(t *testing.T) {
	status := campaign.TopologyStatus{
		Conditions: []campaign.Condition{{
			Type:    campaign.ConditionAsserted,
			Status:  campaign.ConditionFalse,
			Reason:  "CheckFailed",
			Message: "edge 不应能连到 core:5432，但连上了",
		}},
	}
	require.Equal(t, "edge 不应能连到 core:5432，但连上了", status.AssertionMessage())
}

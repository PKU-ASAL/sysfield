package campaign_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

var (
	reconcileNow = time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)
	beforeNow    = reconcileNow.Add(-time.Minute)
	afterNow     = reconcileNow.Add(time.Minute)
)

func pendingAssignment() campaign.Assignment {
	return campaign.Assignment{
		ID:                 "assign-1",
		CampaignID:         "spring25",
		TeamID:             "team-a",
		ScenarioRevisionID: "sha256:abc123",
		TopologyName:       "cf-spring25-team-a-6ca13d52-g0",
		ReadyDeadlineAt:    afterNow,
		Active:             true,
	}
}

func TestRemovedScenarioAbandonmentDoesNotClaimCampaignArchived(t *testing.T) {
	a := pendingAssignment()
	a.Retired = true
	a.Active = false
	action := campaign.Decide(campaign.DecisionInput{Assignment: a, CampaignState: campaign.StateOpen, Now: reconcileNow})
	require.Equal(t, campaign.ActionCommitFailed, action.Kind)
	require.Equal(t, campaign.FailureAbandoned, action.FailureClass)
	require.Equal(t, "scenario removed before assignment completed", action.FailureMessage)
}

func statusWith(phase campaign.Phase, conditions ...campaign.Condition) *campaign.TopologyStatus {
	return &campaign.TopologyStatus{Phase: phase, Conditions: conditions}
}

func TestDecideActionTable(t *testing.T) {
	readyOutcome := campaign.OutcomeReady

	for name, testCase := range map[string]struct {
		assignment    campaign.Assignment
		observed      *campaign.TopologyStatus
		campaignState campaign.State
		rebuildBudget int
		expected      campaign.Action
	}{
		"topology absent before deadline creates it": {
			assignment:    pendingAssignment(),
			observed:      nil,
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionCreate},
		},
		"topology gone is the same as absent": {
			assignment:    pendingAssignment(),
			observed:      statusWith(campaign.PhaseGone),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionCreate},
		},
		"converging before deadline waits": {
			assignment:    pendingAssignment(),
			observed:      statusWith(campaign.PhaseConverging),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionWait},
		},
		"ready commits the ready outcome": {
			assignment: pendingAssignment(),
			observed: statusWith(campaign.PhaseReady,
				campaign.Condition{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionCommitReady},
		},
		"assertion failure carries the author message": {
			assignment: pendingAssignment(),
			observed: statusWith(campaign.PhaseConverging,
				campaign.Condition{
					Type:    campaign.ConditionAsserted,
					Status:  campaign.ConditionFalse,
					Reason:  "CheckFailed",
					Message: "edge 不应能连到 core:5432，但连上了",
				}),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected: campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureAssertionFailed,
				FailureMessage: "edge 不应能连到 core:5432，但连上了",
			},
		},
		"failed within budget rebuilds at the next generation": {
			assignment:    pendingAssignment(),
			observed:      statusWith(campaign.PhaseFailed),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionRebuild, NextGeneration: 1},
		},
		"failed at budget commits rebuild exhausted": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.Generation = 2
				return a
			}(),
			observed:      statusWith(campaign.PhaseFailed),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected: campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureRebuildExhausted,
				FailureMessage: "topology converge failed and the rebuild budget is exhausted",
			},
		},
		"past deadline commits a timeout": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.ReadyDeadlineAt = beforeNow
				return a
			}(),
			observed:      statusWith(campaign.PhaseConverging),
			campaignState: campaign.StateCommitted,
			rebuildBudget: 2,
			expected: campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureTimeout,
				FailureMessage: "assignment did not reach ready before its deadline",
			},
		},
		"terminal assignment in an archived campaign is destroyed": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.Outcome = &readyOutcome
				return a
			}(),
			observed:      statusWith(campaign.PhaseReady),
			campaignState: campaign.StateArchived,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionDestroy},
		},
		"terminal assignment in a closed campaign is left alone": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.Outcome = &readyOutcome
				return a
			}(),
			observed:      statusWith(campaign.PhaseReady),
			campaignState: campaign.StateClosed,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionWait},
		},
		"terminal assignment already gone is cleaned": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.Outcome = &readyOutcome
				return a
			}(),
			observed:      statusWith(campaign.PhaseGone),
			campaignState: campaign.StateArchived,
			rebuildBudget: 2,
			expected:      campaign.Action{Kind: campaign.ActionDestroy},
		},
	} {
		t.Run(name, func(t *testing.T) {
			actual := campaign.Decide(campaign.DecisionInput{
				Assignment:    testCase.assignment,
				Observed:      testCase.observed,
				CampaignState: testCase.campaignState,
				RebuildBudget: testCase.rebuildBudget,
				Now:           reconcileNow,
			})
			require.Equal(t, testCase.expected, actual)
		})
	}
}

// TestDecideKeyedTopologyInvariants pins the existence and damage rules for a
// keyed Apply, which deliberately never publishes a mutable workspace pointer.
// has_hcl=false is therefore the normal value for a live topology and must not
// drive creation or rebuilding. Durable evidence is committed state, an
// in-flight run or a placement; corruption is a placement with no state and no
// run in flight.
func TestDecideTrustsPhaseAndConditionsOnly(t *testing.T) {
	readyCondition := []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}}
	failedAssertion := []campaign.Condition{{Type: campaign.ConditionAsserted, Status: campaign.ConditionFalse, Message: "check failed"}}

	for name, testCase := range map[string]struct {
		observed   *campaign.TopologyStatus
		now        time.Time
		generation int
		expected   campaign.Action
	}{
		"absent observation creates": {
			observed: nil,
			now:      reconcileNow,
			expected: campaign.Action{Kind: campaign.ActionCreate},
		},
		"absent observation past deadline still times out": {
			observed: nil,
			now:      afterNow,
			expected: campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureTimeout,
				FailureMessage: "assignment did not reach ready before its deadline",
			},
		},
		"gone phase creates": {
			observed: &campaign.TopologyStatus{Phase: campaign.PhaseGone},
			now:      reconcileNow,
			expected: campaign.Action{Kind: campaign.ActionCreate},
		},
		"converging waits": {
			observed: &campaign.TopologyStatus{Phase: campaign.PhaseConverging},
			now:      reconcileNow,
			expected: campaign.Action{Kind: campaign.ActionWait},
		},
		"converging past deadline times out": {
			observed: &campaign.TopologyStatus{Phase: campaign.PhaseConverging},
			now:      afterNow,
			expected: campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureTimeout,
				FailureMessage: "assignment did not reach ready before its deadline",
			},
		},
		"destroying waits": {
			observed: &campaign.TopologyStatus{Phase: campaign.PhaseDestroying},
			now:      reconcileNow,
			expected: campaign.Action{Kind: campaign.ActionWait},
		},
		"unknown phase waits instead of creating or rebuilding": {
			observed: &campaign.TopologyStatus{Phase: campaign.PhaseUnknown},
			now:      reconcileNow,
			expected: campaign.Action{Kind: campaign.ActionWait},
		},
		"ready phase with ready condition commits": {
			observed: &campaign.TopologyStatus{Phase: campaign.PhaseReady, Conditions: readyCondition},
			now:      reconcileNow,
			expected: campaign.Action{Kind: campaign.ActionCommitReady},
		},
		"ready phase without a ready condition waits for a verdict": {
			observed: &campaign.TopologyStatus{Phase: campaign.PhaseReady},
			now:      reconcileNow,
			expected: campaign.Action{Kind: campaign.ActionWait},
		},
		"failed assertion commits its message": {
			observed: &campaign.TopologyStatus{Phase: campaign.PhaseFailed, Conditions: failedAssertion},
			now:      reconcileNow,
			expected: campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureAssertionFailed,
				FailureMessage: "check failed",
			},
		},
		"failed phase rebuilds": {
			observed: &campaign.TopologyStatus{Phase: campaign.PhaseFailed},
			now:      reconcileNow,
			expected: campaign.Action{Kind: campaign.ActionRebuild, NextGeneration: 1},
		},
		"destroyed phase rebuilds": {
			observed: &campaign.TopologyStatus{Phase: campaign.PhaseDestroyed},
			now:      reconcileNow,
			expected: campaign.Action{Kind: campaign.ActionRebuild, NextGeneration: 1},
		},
		"failed phase at the rebuild budget commits a failure": {
			observed:   &campaign.TopologyStatus{Phase: campaign.PhaseFailed},
			now:        reconcileNow,
			generation: 2,
			expected: campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureRebuildExhausted,
				FailureMessage: "topology converge failed and the rebuild budget is exhausted",
			},
		},
		"destroyed phase at the rebuild budget commits a failure": {
			observed:   &campaign.TopologyStatus{Phase: campaign.PhaseDestroyed},
			now:        reconcileNow,
			generation: 2,
			expected: campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureRebuildExhausted,
				FailureMessage: "topology was destroyed and rebuild budget is exhausted",
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			assignment := pendingAssignment()
			assignment.Generation = testCase.generation
			actual := campaign.Decide(campaign.DecisionInput{
				Assignment:    assignment,
				Observed:      testCase.observed,
				CampaignState: campaign.StateCommitted,
				RebuildBudget: 2,
				Now:           testCase.now,
			})
			require.Equal(t, testCase.expected, actual)
		})
	}
}

// TestDecideArchivedCampaign covers the cleanup semantics an archived campaign
// imposes on its assignments — terminal or not. Convergence has stopped, so
// what remains is: destroy any live topology, abandon anything that never
// reached terminal, and leave alone what is already gone.
func TestDecideArchivedCampaign(t *testing.T) {
	readyOutcome := campaign.OutcomeReady
	liveTopology := statusWith(campaign.PhaseConverging)

	for name, testCase := range map[string]struct {
		assignment campaign.Assignment
		observed   *campaign.TopologyStatus
		expected   campaign.Action
	}{
		"pending assignment with a live topology is destroyed": {
			assignment: pendingAssignment(),
			observed:   liveTopology,
			expected:   campaign.Action{Kind: campaign.ActionDestroy},
		},
		"pending assignment with no topology is abandoned": {
			assignment: pendingAssignment(),
			observed:   nil,
			expected: campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureAbandoned,
				FailureMessage: "campaign archived before the assignment converged",
			},
		},
		"reset generation without a current topology is destroyed": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.Generation = 1
				return a
			}(),
			observed: nil,
			expected: campaign.Action{Kind: campaign.ActionDestroy},
		},
		"pending assignment with an explicit gone status is cleaned": {
			assignment: pendingAssignment(),
			observed:   statusWith(campaign.PhaseGone),
			expected:   campaign.Action{Kind: campaign.ActionDestroy},
		},
		"pending assignment with a destroyed topology is cleaned": {
			assignment: pendingAssignment(),
			observed:   statusWith(campaign.PhaseDestroyed),
			expected:   campaign.Action{Kind: campaign.ActionDestroy},
		},
		"terminal assignment with a live topology is destroyed": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.Outcome = &readyOutcome
				return a
			}(),
			observed: liveTopology,
			expected: campaign.Action{Kind: campaign.ActionDestroy},
		},
		"terminal assignment already gone is cleaned": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.Outcome = &readyOutcome
				return a
			}(),
			observed: statusWith(campaign.PhaseGone),
			expected: campaign.Action{Kind: campaign.ActionDestroy},
		},
		"terminal assignment already destroyed is cleaned": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				a.Outcome = &readyOutcome
				return a
			}(),
			observed: statusWith(campaign.PhaseDestroyed),
			expected: campaign.Action{Kind: campaign.ActionDestroy},
		},
		"destroyed assignment is left alone even with a live topology": {
			assignment: func() campaign.Assignment {
				a := pendingAssignment()
				destroyed := campaign.OutcomeDestroyed
				a.Outcome = &destroyed
				return a
			}(),
			observed: liveTopology,
			expected: campaign.Action{Kind: campaign.ActionWait},
		},
	} {
		t.Run(name, func(t *testing.T) {
			actual := campaign.Decide(campaign.DecisionInput{
				Assignment:    testCase.assignment,
				Observed:      testCase.observed,
				CampaignState: campaign.StateArchived,
				RebuildBudget: 2,
				Now:           reconcileNow,
			})
			require.Equal(t, testCase.expected, actual)
		})
	}
}

func TestReadyWinsOverAnExpiredDeadline(t *testing.T) {
	// A topology that converged before the deadline must not be failed by a
	// reconciler pass that happens to run after it. Otherwise a slow scan turns
	// working environments into failures.
	assignment := pendingAssignment()
	assignment.ReadyDeadlineAt = beforeNow

	action := campaign.Decide(campaign.DecisionInput{
		Assignment: assignment,
		Observed: statusWith(campaign.PhaseReady,
			campaign.Condition{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}),
		CampaignState: campaign.StateCommitted,
		RebuildBudget: 2,
		Now:           reconcileNow,
	})

	require.Equal(t, campaign.Action{Kind: campaign.ActionCommitReady}, action)
}

func TestAssertionFailureWinsOverTheDeadline(t *testing.T) {
	// Both are terminal failures, but assertion_failed carries the scenario
	// author's message while timeout carries nothing. Prefer the diagnosable one.
	assignment := pendingAssignment()
	assignment.ReadyDeadlineAt = beforeNow

	action := campaign.Decide(campaign.DecisionInput{
		Assignment: assignment,
		Observed: statusWith(campaign.PhaseConverging,
			campaign.Condition{
				Type:    campaign.ConditionAsserted,
				Status:  campaign.ConditionFalse,
				Message: "portal /health 未就绪：exit=7",
			}),
		CampaignState: campaign.StateCommitted,
		RebuildBudget: 2,
		Now:           reconcileNow,
	})

	require.Equal(t, campaign.FailureAssertionFailed, action.FailureClass)
	require.Equal(t, "portal /health 未就绪：exit=7", action.FailureMessage)
}

func TestDecideIsPure(t *testing.T) {
	// Calling twice with the same input must return the same action and must not
	// mutate the input. The reconciler relies on this to run without leader
	// election: two instances deciding concurrently is harmless.
	assignment := pendingAssignment()
	observed := statusWith(campaign.PhaseConverging)
	input := campaign.DecisionInput{
		Assignment:    assignment,
		Observed:      observed,
		CampaignState: campaign.StateCommitted,
		RebuildBudget: 2,
		Now:           reconcileNow,
	}

	first := campaign.Decide(input)
	second := campaign.Decide(input)

	require.Equal(t, first, second)
	require.Equal(t, assignment, input.Assignment)
	require.Equal(t, campaign.PhaseConverging, observed.Phase)
}

// TestDecideSuspendsInactiveAssignment locks in the reversible-release contract:
// an inactive (suspended) assignment releases a live topology, and a gone or
// absent topology is already released so it just waits.
func TestDecideSuspendsInactiveAssignment(t *testing.T) {
	assignment := pendingAssignment()
	assignment.Active = false

	live := campaign.Decide(campaign.DecisionInput{
		Assignment:    assignment,
		Observed:      statusWith(campaign.PhaseReady),
		CampaignState: campaign.StateOpen,
		Now:           reconcileNow,
	})
	require.Equal(t, campaign.ActionSuspend, live.Kind)

	released := campaign.Decide(campaign.DecisionInput{
		Assignment:    assignment,
		Observed:      statusWith(campaign.PhaseGone),
		CampaignState: campaign.StateOpen,
		Now:           reconcileNow,
	})
	require.Equal(t, campaign.ActionWait, released.Kind)

	destroyed := campaign.Decide(campaign.DecisionInput{
		Assignment:    assignment,
		Observed:      statusWith(campaign.PhaseDestroyed),
		CampaignState: campaign.StateOpen,
		Now:           reconcileNow,
	})
	require.Equal(t, campaign.ActionWait, destroyed.Kind, "a completed destroy must not be destroyed again")
}

// TestDecideRebuildsDestroyedTopology: a live assignment whose topology was
// released (destroy completed, metadata retained) still expects resources.
// Rebuild while budget remains; report exhaustion with the specific reason.
func TestDecideRebuildsDestroyedTopology(t *testing.T) {
	assignment := pendingAssignment()

	rebuild := campaign.Decide(campaign.DecisionInput{
		Assignment:    assignment,
		Observed:      statusWith(campaign.PhaseDestroyed),
		CampaignState: campaign.StateOpen,
		RebuildBudget: 3,
		Now:           reconcileNow,
	})
	require.Equal(t, campaign.ActionRebuild, rebuild.Kind)
	require.Equal(t, 1, rebuild.NextGeneration)

	assignment.Generation = 3
	exhausted := campaign.Decide(campaign.DecisionInput{
		Assignment:    assignment,
		Observed:      statusWith(campaign.PhaseDestroyed),
		CampaignState: campaign.StateOpen,
		RebuildBudget: 3,
		Now:           reconcileNow,
	})
	require.Equal(t, campaign.ActionCommitFailed, exhausted.Kind)
	require.Equal(t, campaign.FailureRebuildExhausted, exhausted.FailureClass)
	require.Contains(t, exhausted.FailureMessage, "destroyed")
}

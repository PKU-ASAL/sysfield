package campaign

// Decide maps expected state plus observed state to the single action the
// reconciler should take for one assignment. It performs no IO, reads no clock
// and mutates nothing, so two reconciler instances deciding concurrently is
// harmless and no leader election is needed.
//
// Ordering matters and is deliberate:
//
//  1. Terminal assignments only ever need cleanup.
//  2. Ready wins over everything, including an expired deadline: a topology
//     that converged in time must not be failed by a late scan.
//  3. An evaluated assertion failure wins over the deadline, because it carries
//     the scenario author's own message while a timeout carries nothing.
//  4. Only then does the deadline apply.
func Decide(in DecisionInput) Action {
	if in.Assignment.IsTerminal() {
		return decideTerminal(in)
	}

	if in.Observed != nil && in.Observed.IsReady() {
		return Action{Kind: ActionCommitReady}
	}

	if in.Observed != nil && in.Observed.AssertionFailed() {
		return Action{
			Kind:           ActionCommitFailed,
			FailureClass:   FailureAssertionFailed,
			FailureMessage: in.Observed.AssertionMessage(),
		}
	}

	if !in.Now.Before(in.Assignment.ReadyDeadlineAt) {
		return Action{
			Kind:           ActionCommitFailed,
			FailureClass:   FailureTimeout,
			FailureMessage: "assignment did not reach ready before its deadline",
		}
	}

	if in.Observed == nil || in.Observed.Phase == PhaseGone {
		return Action{Kind: ActionCreate}
	}

	if in.Observed.Phase == PhaseFailed {
		if in.Assignment.Generation < in.RebuildBudget {
			return Action{Kind: ActionRebuild, NextGeneration: in.Assignment.Generation + 1}
		}
		return Action{
			Kind:           ActionCommitFailed,
			FailureClass:   FailureRebuildExhausted,
			FailureMessage: "topology converge failed and the rebuild budget is exhausted",
		}
	}

	return Action{Kind: ActionWait}
}

// decideTerminal handles assignments that already have an outcome. Their
// topologies survive until the campaign is archived, so that a closed campaign
// still allows forensics on what the teams did.
func decideTerminal(in DecisionInput) Action {
	if in.CampaignState != StateArchived {
		return Action{Kind: ActionWait}
	}
	if in.Observed == nil || in.Observed.Phase == PhaseGone {
		return Action{Kind: ActionWait}
	}
	return Action{Kind: ActionDestroy}
}

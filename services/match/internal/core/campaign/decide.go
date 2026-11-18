package campaign

// Decide maps expected state plus observed state to the single action the
// reconciler should take for one assignment. It performs no IO, reads no clock
// and mutates nothing, so two reconciler instances deciding concurrently is
// harmless and no leader election is needed.
//
// The decision trusts only the runtime's phase and conditions. Raw workspace facts
// (has_hcl/has_state/placement) are not inputs: keyed and unkeyed applies
// publish different mutable files, and convergence must not depend on that.
//
// Ordering matters and is deliberate:
//
//  1. An archived campaign means cleanup: stop converging, destroy any
//     remaining topology, abandon anything that never reached terminal.
//  2. Terminal assignments only ever need cleanup — but a non-archived
//     campaign keeps their topologies for forensics, so they just wait.
//  3. Ready wins over everything, including an expired deadline: a topology
//     that converged in time must not be failed by a late scan.
//  4. An evaluated assertion failure wins over the deadline, because it carries
//     the scenario author's own message while a timeout carries nothing.
//  5. Absence is authoritative: phase=gone (or no observation at all) means
//     the runtime has no workspace, state, run or placement for this topology.
//  6. Only then does the deadline apply.
func Decide(in DecisionInput) Action {
	if in.CampaignState == StateArchived || in.Assignment.Retired {
		return decideArchived(in)
	}

	if !in.Assignment.Active {
		return decideSuspended(in)
	}

	if in.Assignment.IsTerminal() {
		return Action{Kind: ActionWait}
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

	// PhaseGone is the runtime's authoritative absence; a nil observation (404) is
	// the same fact. The deadline still wins over creation: past it the
	// assignment must fail, not start new work.
	absent := in.Observed == nil || in.Observed.Phase == PhaseGone
	if absent {
		if !in.Now.Before(in.Assignment.ReadyDeadlineAt) {
			return Action{
				Kind:           ActionCommitFailed,
				FailureClass:   FailureTimeout,
				FailureMessage: "assignment did not reach ready before its deadline",
			}
		}
		return Action{Kind: ActionCreate}
	}

	if !in.Now.Before(in.Assignment.ReadyDeadlineAt) {
		return Action{
			Kind:           ActionCommitFailed,
			FailureClass:   FailureTimeout,
			FailureMessage: "assignment did not reach ready before its deadline",
		}
	}

	// A failed convergence and a released topology both leave an assignment
	// that still expects resources. Rebuild while budget remains.
	switch in.Observed.Phase {
	case PhaseFailed, PhaseDestroyed:
		if in.Assignment.Generation < in.RebuildBudget {
			return Action{Kind: ActionRebuild, NextGeneration: in.Assignment.Generation + 1}
		}
		if in.Observed.Phase == PhaseDestroyed {
			return Action{
				Kind:           ActionCommitFailed,
				FailureClass:   FailureRebuildExhausted,
				FailureMessage: "topology was destroyed and rebuild budget is exhausted",
			}
		}
		return Action{
			Kind:           ActionCommitFailed,
			FailureClass:   FailureRebuildExhausted,
			FailureMessage: "topology converge failed and the rebuild budget is exhausted",
		}
	}

	// converging, destroying, unknown, or a ready phase whose conditions were
	// not the source of the first check: no terminal verdict yet, so wait.
	return Action{Kind: ActionWait}
}

// decideSuspended handles a suspended (inactive) assignment: its live topology,
// if any, is released and its access revoked. It deliberately writes no
// terminal outcome and releases no subnet slot, so reactivation re-applies the
// same generation.
func decideSuspended(in DecisionInput) Action {
	if in.Observed != nil && in.Observed.Phase != PhaseGone && in.Observed.Phase != PhaseDestroyed {
		return Action{Kind: ActionSuspend}
	}
	return Action{Kind: ActionWait}
}

// decideArchived handles every assignment in an archived campaign, terminal or
// not: convergence has stopped, so what remains is cleanup. An existing
// topology is destroyed; an assignment that never reached terminal is
// abandoned (a new failure class, distinct from timeout/assertion, because the
// cause is the campaign ending, not the topology failing); a terminal
// assignment whose topology is already gone has nothing left to do.
//
// The destroy-then-abandon ordering across two rounds is fine — the reconciler
// is idempotent, so a pending assignment with a live topology is destroyed one
// round and abandoned the next.
func decideArchived(in DecisionInput) Action {
	if in.Assignment.Outcome != nil && *in.Assignment.Outcome == OutcomeDestroyed && (!in.CleanupTracked || in.CleanupComplete) {
		// The topology was already released and the assignment marked
		// destroyed; there is nothing left to do. This check must come before
		// the "live topology → destroy" test: a completed destroy keeps the
		// workspace metadata and reports a non-gone phase until deletion, so
		// without it the reconciler would destroy the same topology forever.
		return Action{Kind: ActionWait}
	}
	if in.Observed != nil && in.Observed.Phase != PhaseGone && in.Observed.Phase != PhaseDestroyed {
		return Action{Kind: ActionDestroy}
	}
	if in.Assignment.Generation > 0 {
		// A reset retains its older topology for forensics. Even if the current
		// generation was never applied, archive must enter the destroy path so
		// the executor can remove those retained generations.
		return Action{Kind: ActionDestroy}
	}
	if in.Observed != nil && (in.Observed.Phase == PhaseGone || in.Observed.Phase == PhaseDestroyed) {
		// A gone status may still represent a runtime workspace, and a destroyed
		// one still has metadata; route both through destroy so the executor can
		// delete metadata before releasing the slot.
		return Action{Kind: ActionDestroy}
	}
	if !in.Assignment.IsTerminal() {
		return Action{
			Kind:           ActionCommitFailed,
			FailureClass:   FailureAbandoned,
			FailureMessage: in.Assignment.AbandonmentMessage(),
		}
	}
	return Action{Kind: ActionDestroy}
}

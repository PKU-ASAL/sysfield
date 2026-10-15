package campaign

// Decide maps expected state plus observed state to the single action the
// reconciler should take for one assignment. It performs no IO, reads no clock
// and mutates nothing, so two reconciler instances deciding concurrently is
// harmless and no leader election is needed.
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
//  5. Only then does the deadline apply.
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

	if in.WaitForStateDuringConverging && in.Observed != nil && in.Observed.Phase == PhaseConverging && !in.Observed.HasState {
		if in.Now.Before(in.Assignment.ReadyDeadlineAt) {
			return Action{Kind: ActionWait}
		}
		return Action{Kind: ActionCommitFailed, FailureClass: FailureTimeout, FailureMessage: "assignment did not reach ready before its deadline"}
	}

	// A persisted workspace without its HCL or state is corrupt, not a healthy
	// converging topology. Rebuild it while the assignment still has budget.
	if in.Observed != nil && in.Observed.ArtifactKnown && (!in.Observed.HasHCL || !in.Observed.HasState) {
		if in.Assignment.Generation < in.RebuildBudget {
			return Action{Kind: ActionRebuild, NextGeneration: in.Assignment.Generation + 1}
		}
		return Action{Kind: ActionCommitFailed, FailureClass: FailureRebuildExhausted, FailureMessage: "topology artifact or state is missing and rebuild budget is exhausted"}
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

// decideSuspended handles a suspended (inactive) assignment: its live topology,
// if any, is released and its access revoked. It deliberately writes no
// terminal outcome and releases no subnet slot, so reactivation re-applies the
// same generation.
func decideSuspended(in DecisionInput) Action {
	if in.Observed != nil && in.Observed.Phase != PhaseGone {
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
		// the "live topology → destroy" test, because sysbox's destroy keeps
		// the workspace (has_hcl/has_state stay true, phase stays non-gone),
		// so without it the reconciler would destroy the same topology forever.
		return Action{Kind: ActionWait}
	}
	if in.Observed != nil && in.Observed.Phase != PhaseGone {
		return Action{Kind: ActionDestroy}
	}
	if in.Assignment.Generation > 0 {
		// A reset retains its older topology for forensics. Even if the current
		// generation was never applied, archive must enter the destroy path so
		// the executor can remove those retained generations.
		return Action{Kind: ActionDestroy}
	}
	if in.Observed != nil && in.Observed.Phase == PhaseGone {
		// A gone status may still represent a sysbox workspace. Route it through
		// destroy so the executor can delete metadata before releasing the slot.
		return Action{Kind: ActionDestroy}
	}
	if !in.Assignment.IsTerminal() {
		return Action{
			Kind:           ActionCommitFailed,
			FailureClass:   FailureAbandoned,
			FailureMessage: "campaign archived before the assignment converged",
		}
	}
	return Action{Kind: ActionDestroy}
}

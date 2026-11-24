package reconcile

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
)

// executor derives inputs and commits terminal lifecycle decisions. External
// mutations belong to the durable operation executors.
type executor struct {
	store     AssignmentStore
	clock     Clock
	masterKey []byte
}

// applyInputs builds the sensitive inputs map for one assignment's apply. Each
// flag's plaintext is never stored, so it is re-derived here from
// (masterKey, assignmentID, generation, flagName) via canary.DeriveValue — the
// deterministic strategy whose whole point is that the reconciler can reproduce
// the value at apply time without anyone persisting it. An assignment whose
// scenario declared no flags gets only team_index, which is a legitimate apply.
func (e *executor) applyInputs(record AssignmentRecord, subnetIndex int) map[string]string {
	// team_index is the established scenario input name. Its value now comes
	// from the persistent generation allocator rather than a lossy assignment-id
	// hash, so concurrent environments and retained reset generations cannot
	// request the same Docker CIDR.
	inputs := map[string]string{
		"team_index": strconv.Itoa(subnetIndex),
	}
	for _, flag := range record.Assignment.CanaryFlags {
		inputs[flag.Name] = string(canary.DeriveValue(e.masterKey, record.Assignment.ID, record.Assignment.Generation, flag.Name))
	}
	return inputs
}

// commitReady writes the terminal ready outcome. Per docs/concepts/architecture.md
// 第三节, a terminal write always detaches from the request context: a
// caller that cancelled ctx (process shutdown, a request timing out) must
// not prevent an already-decided terminal outcome from landing.
func (e *executor) commitReady(ctx context.Context, record AssignmentRecord, observed *campaign.TopologyStatus) error {
	detached, cancel := terminalContext(ctx)
	defer cancel()
	_, err := e.store.CommitReady(detached, record.Assignment.ID, record.Version, NewReadyEvent(record.Assignment.ID, e.clock.Now(), phaseOf(observed)))
	if err != nil {
		return fmt.Errorf("commit ready: %w", err)
	}
	return nil
}

func terminalContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
}

func (e *executor) commitFailed(ctx context.Context, record AssignmentRecord, action campaign.Action, observed *campaign.TopologyStatus) error {
	saw, conditions := conditionsSnapshot(observed)
	event, err := NewFailureEvent(record.Assignment.ID, e.clock.Now(), phaseOf(observed), action.FailureClass, action.FailureMessage, saw, conditions)
	if err != nil {
		return fmt.Errorf("build failure event: %w", err)
	}
	detached, cancel := terminalContext(ctx)
	defer cancel()
	commit := e.store.CommitFailed
	if (record.CampaignState == campaign.StateArchived || record.Assignment.Retired) && action.FailureClass == campaign.FailureAbandoned {
		commit = e.store.CommitAbandoned
	}
	_, err = commit(detached, record.Assignment.ID, record.Version, action.FailureClass, action.FailureMessage, event)
	if err != nil {
		return fmt.Errorf("commit failed: %w", err)
	}
	return nil
}

func (e *executor) commitDestroyed(ctx context.Context, record AssignmentRecord, absentRelease bool) error {
	detached, cancel := terminalContext(ctx)
	defer cancel()
	from := ""
	if record.Assignment.Outcome != nil {
		from = string(*record.Assignment.Outcome)
	}
	_, err := e.store.CommitDestroyed(detached, record.Assignment.ID, record.Version, NewDestroyedEvent(record.Assignment.ID, e.clock.Now(), from, absentRelease))
	if err != nil {
		return fmt.Errorf("commit destroyed: %w", err)
	}
	return nil
}

// phaseOf returns observed's phase as a string, or campaign.PhaseGone's
// string form when no topology was ever observed — the same meaning
// Observed == nil carries in campaign.DecisionInput.
func phaseOf(observed *campaign.TopologyStatus) string {
	if observed == nil {
		return string(campaign.PhaseGone)
	}
	return string(observed.Phase)
}

// conditionsSnapshot returns whether any topology status existed at all, plus
// the runtime's own reported conditions verbatim.
//
// Nothing is invented in either case. Conditions are owned by the runtime, and a
// fabricated entry would leave the append-only ledger unable to distinguish
// what the runtime said from what sysfield made up. When no topology was observed
// the absence is itself the diagnosis, recorded as Observed=false with
// FromPhase "gone"; when one was observed but reported no conditions, that is
// simply what the runtime had to say.
func conditionsSnapshot(observed *campaign.TopologyStatus) (bool, []campaign.Condition) {
	if observed == nil {
		return false, nil
	}
	return true, observed.Conditions
}

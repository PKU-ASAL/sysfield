package reconcile

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
)

// executor turns one campaign.Action into port calls. It is the only place
// in this package that touches TopologyActuator or AssignmentStore's Commit
// methods; Loop itself only decides which action to run.
type executor struct {
	store          AssignmentStore
	observer       TopologyObserver
	actuator       TopologyActuator
	events         EventAppender
	clock          Clock
	masterKey      []byte
	accessReleaser AccessReleaser
}

// run executes action against record. currentName is this round's derived
// name for the assignment's generation as loaded (before action is applied);
// observed is the same TopologyStatus campaign.Decide already looked at, so
// the executor never re-observes.
//
// It returns the topology name that now belongs to this assignment once the
// action has landed. An empty string means the action left the assignment's
// claimed generation unchanged, and the caller should keep treating
// currentName as claimed for orphan-reporting purposes.
func (e *executor) run(
	ctx context.Context,
	record AssignmentRecord,
	action campaign.Action,
	currentName string,
	observed *campaign.TopologyStatus,
) (advancedName string, err error) {
	switch action.Kind {
	case campaign.ActionWait:
		return "", nil

	case campaign.ActionCreate:
		return "", e.create(ctx, record, currentName, observed)

	case campaign.ActionRebuild:
		return e.rebuild(ctx, record, action, currentName, observed)

	case campaign.ActionCommitReady:
		return "", e.commitReady(ctx, record, observed)

	case campaign.ActionCommitFailed:
		return "", e.commitFailed(ctx, record, action, observed)

	case campaign.ActionDestroy:
		return "", e.destroyArchived(ctx, record, observed)

	case campaign.ActionSuspend:
		return "", e.suspend(ctx, record)

	default:
		return "", fmt.Errorf("reconcile: unknown action kind %q", action.Kind)
	}
}

// create applies the topology for the first time this generation. Apply is
// an upsert over a deterministic name (see TopologyActuator's doc), so this
// needs no "does it already exist" check: two racing loops both calling
// create just upsert the same name twice.
func (e *executor) create(ctx context.Context, record AssignmentRecord, name string, observed *campaign.TopologyStatus) error {
	subnetIndex, err := e.store.ReserveSubnet(ctx, record.Assignment.ID, record.Assignment.Generation)
	if err != nil {
		if errors.Is(err, ErrSubnetExhausted) {
			return e.commitFailed(ctx, record, campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureSubnetExhausted,
				FailureMessage: "subnet allocation capacity exhausted",
			}, observed)
		}
		return fmt.Errorf("reserve subnet: %w", err)
	}
	if err := e.actuator.Apply(ctx, name, record.Assignment.SysboxRevision, e.applyInputs(record, subnetIndex)); err != nil {
		saw, conditions := conditionsSnapshot(observed)
		_ = e.events.Append(context.WithoutCancel(ctx), NewDiagnosticEvent(record.Assignment.ID, e.clock.Now(), phaseOf(observed), "apply_failed", err.Error(), saw, conditions))
		return fmt.Errorf("apply: %w", err)
	}
	if err := e.events.Append(ctx, NewCreatedEvent(record.Assignment.ID, e.clock.Now())); err != nil {
		return fmt.Errorf("append created event: %w", err)
	}
	return nil
}

// applyInputs builds the sensitive inputs map for one assignment's apply. Each
// flag's plaintext is never stored, so it is re-derived here from
// (masterKey, assignmentID, flagName) via canary.DeriveValue — the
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
		inputs[flag.Name] = string(canary.DeriveValue(e.masterKey, record.Assignment.ID, flag.Name))
	}
	return inputs
}

// rebuild first claims the next generation and its subnet, then tears down the
// old topology. This makes a lost CAS harmless and keeps reset forensics intact.
func (e *executor) rebuild(ctx context.Context, record AssignmentRecord, action campaign.Action, currentName string, observed *campaign.TopologyStatus) (string, error) {
	ok, err := e.store.CommitRebuild(ctx, record.Assignment.ID, record.Version, action.NextGeneration)
	if err != nil {
		if errors.Is(err, ErrSubnetExhausted) {
			return "", e.commitFailed(ctx, record, campaign.Action{
				Kind:           campaign.ActionCommitFailed,
				FailureClass:   campaign.FailureSubnetExhausted,
				FailureMessage: "subnet allocation capacity exhausted",
			}, observed)
		}
		return "", fmt.Errorf("commit rebuild: %w", err)
	}
	if !ok {
		// Another writer already advanced this assignment's generation.
		// Decision idempotence: the loser does nothing further.
		return "", nil
	}

	nextName, err := campaign.DeriveTopologyName(
		record.Assignment.CampaignID, record.Assignment.TeamID, record.Assignment.ScenarioRevisionID, action.NextGeneration)
	if err != nil {
		return "", fmt.Errorf("derive next generation name: %w", err)
	}
	if err := e.actuator.Destroy(ctx, currentName); err != nil {
		return nextName, fmt.Errorf("destroy current generation: %w", err)
	}
	subnetIndex, err := e.store.ReserveSubnet(ctx, record.Assignment.ID, action.NextGeneration)
	if err != nil {
		return nextName, fmt.Errorf("reserve rebuilt subnet: %w", err)
	}
	if err := e.actuator.Apply(ctx, nextName, record.Assignment.SysboxRevision, e.applyInputs(record, subnetIndex)); err != nil {
		saw, conditions := conditionsSnapshot(observed)
		_ = e.events.Append(context.WithoutCancel(ctx), NewDiagnosticEvent(record.Assignment.ID, e.clock.Now(), phaseOf(observed), "rebuild_apply_failed", err.Error(), saw, conditions))
		return nextName, fmt.Errorf("apply next generation: %w", err)
	}
	if err := e.events.Append(ctx, NewRebuildEvent(record.Assignment.ID, e.clock.Now(), action.NextGeneration)); err != nil {
		return nextName, fmt.Errorf("append rebuild event: %w", err)
	}
	return nextName, nil
}

// commitReady writes the terminal ready outcome. Per docs/architecture.md
// 第三节, a terminal write always detaches from the request context: a
// caller that cancelled ctx (process shutdown, a request timing out) must
// not prevent an already-decided terminal outcome from landing.
func (e *executor) commitReady(ctx context.Context, record AssignmentRecord, observed *campaign.TopologyStatus) error {
	detached := context.WithoutCancel(ctx)

	ok, err := e.store.CommitReady(detached, record.Assignment.ID, record.Version)
	if err != nil {
		return fmt.Errorf("commit ready: %w", err)
	}
	if !ok {
		// Another writer already committed this assignment's outcome.
		return nil
	}

	event := NewReadyEvent(record.Assignment.ID, e.clock.Now(), phaseOf(observed))
	if err := e.events.Append(detached, event); err != nil {
		return fmt.Errorf("append ready event: %w", err)
	}
	return nil
}

// commitFailed writes the terminal failed outcome, same detachment rationale
// as commitReady. The event it builds always says something about what was
// observed — either sysbox's own conditions, or an explicit record that there
// was nothing to observe — which is what keeps NewFailureEvent's
// ErrMissingObservation guard from ever firing here.
func (e *executor) commitFailed(ctx context.Context, record AssignmentRecord, action campaign.Action, observed *campaign.TopologyStatus) error {
	detached := context.WithoutCancel(ctx)

	commit := e.store.CommitFailed
	if record.CampaignState == campaign.StateArchived && action.FailureClass == campaign.FailureAbandoned {
		commit = e.store.CommitAbandoned
	}
	ok, err := commit(detached, record.Assignment.ID, record.Version, action.FailureClass, action.FailureMessage)
	if err != nil {
		return fmt.Errorf("commit failed: %w", err)
	}
	if !ok {
		return nil
	}

	sawTopology, conditions := conditionsSnapshot(observed)
	event, err := NewFailureEvent(
		record.Assignment.ID, e.clock.Now(), phaseOf(observed),
		action.FailureClass, action.FailureMessage, sawTopology, conditions)
	if err != nil {
		// conditionsSnapshot returns exactly one of the two accepted forms, so
		// ErrMissingObservation cannot actually fire here; this branch only
		// guards against that invariant ever silently breaking.
		return fmt.Errorf("build failure event: %w", err)
	}
	if err := e.events.Append(detached, event); err != nil {
		return fmt.Errorf("append failure event: %w", err)
	}
	return nil
}

// destroyArchived releases every topology generation of an archived assignment,
// then marks the assignment destroyed. Reset deliberately keeps prior
// generations for forensics, so archive must remove every deterministic name
// before its address-space slots can be released.
func (e *executor) destroyArchived(ctx context.Context, record AssignmentRecord, observed *campaign.TopologyStatus) error {
	if e.accessReleaser != nil {
		if err := e.accessReleaser.RevokeAccess(context.WithoutCancel(ctx), record.Assignment.ID); err != nil {
			return fmt.Errorf("revoke archived assignment access: %w", err)
		}
	}
	if releaser, ok := e.actuator.(ArchiveReleaser); ok {
		for generation := 0; generation <= record.Assignment.Generation; generation++ {
			name, err := campaign.DeriveTopologyName(record.Assignment.CampaignID, record.Assignment.TeamID, record.Assignment.ScenarioRevisionID, generation)
			if err != nil {
				return fmt.Errorf("derive archived topology name: %w", err)
			}
			if err := releaser.Release(ctx, name); err != nil {
				return fmt.Errorf("release archived topology: %w", err)
			}
		}
		ok, err := e.store.CommitDestroyed(context.WithoutCancel(ctx), record.Assignment.ID, record.Version)
		if err != nil {
			return fmt.Errorf("commit destroyed: %w", err)
		}
		if !ok {
			return nil
		}
		return e.events.Append(context.WithoutCancel(ctx), NewDestroyedEvent(record.Assignment.ID, e.clock.Now(), phaseOf(observed)))
	}
	for generation := 0; generation <= record.Assignment.Generation; generation++ {
		name, err := campaign.DeriveTopologyName(
			record.Assignment.CampaignID,
			record.Assignment.TeamID,
			record.Assignment.ScenarioRevisionID,
			generation,
		)
		if err != nil {
			return fmt.Errorf("derive archived topology name: %w", err)
		}
		if err := e.actuator.Destroy(ctx, name); err != nil {
			return fmt.Errorf("destroy archived topology: %w", err)
		}
		if syncDestroyer, ok := e.actuator.(interface{ DestroySynchronous() bool }); ok && syncDestroyer.DestroySynchronous() {
			if err := e.actuator.Delete(ctx, name); err != nil {
				return fmt.Errorf("delete archived topology metadata: %w", err)
			}
			continue
		}
		status, err := e.observer.Observe(ctx, name)
		if err != nil {
			return fmt.Errorf("observe archived topology teardown: %w", err)
		}
		if status != nil && status.Phase != campaign.PhaseGone {
			// sysbox accepted the destroy but has not finished releasing resources;
			// keep metadata and the subnet claim until a later round observes gone.
			return nil
		}
		// Destroy releases resources but leaves sysbox's workspace metadata behind
		// (has_hcl/has_state stay true). Delete runs before CommitDestroyed so a
		// failure remains retryable and no subnet is released prematurely.
		if err := e.actuator.Delete(ctx, name); err != nil {
			return fmt.Errorf("delete archived topology metadata: %w", err)
		}
	}

	detached := context.WithoutCancel(ctx)

	ok, err := e.store.CommitDestroyed(detached, record.Assignment.ID, record.Version)
	if err != nil {
		return fmt.Errorf("commit destroyed: %w", err)
	}
	if !ok {
		// Another loop already destroyed this assignment; do nothing further.
		return nil
	}

	fromPhase := ""
	if record.Assignment.Outcome != nil {
		fromPhase = string(*record.Assignment.Outcome)
	}
	if err := e.events.Append(detached, NewDestroyedEvent(record.Assignment.ID, e.clock.Now(), fromPhase)); err != nil {
		return fmt.Errorf("append destroyed event: %w", err)
	}
	return nil
}

// suspend releases resources and metadata while retaining generation/subnet.
// The switch transaction already persisted access revocations. Unfinished
// teardown remains durable even if the contestant has reactivated meanwhile.
func (e *executor) suspend(ctx context.Context, record AssignmentRecord) error {
	name, err := campaign.DeriveTopologyName(record.Assignment.CampaignID, record.Assignment.TeamID, record.Assignment.ScenarioRevisionID, record.Assignment.Generation)
	if err != nil {
		return err
	}
	if releaser, ok := e.actuator.(ArchiveReleaser); ok {
		// Production Sysbox Release waits for its accepted destroy run, handles
		// missing workspaces, and deletes metadata only after completed teardown.
		if err := releaser.Release(ctx, name); err != nil {
			return fmt.Errorf("release suspended topology: %w", err)
		}
	} else {
		if err := e.actuator.Destroy(ctx, name); err != nil {
			return fmt.Errorf("destroy suspended topology: %w", err)
		}
		synchronous := false
		if syncDestroyer, ok := e.actuator.(interface{ DestroySynchronous() bool }); ok {
			synchronous = syncDestroyer.DestroySynchronous()
		}
		if !synchronous {
			status, err := e.observer.Observe(ctx, name)
			if err != nil {
				return fmt.Errorf("observe suspended teardown: %w", err)
			}
			if status != nil && status.Phase != campaign.PhaseGone {
				return nil
			}
		}
		if err := e.actuator.Delete(ctx, name); err != nil {
			return fmt.Errorf("delete suspended topology metadata: %w", err)
		}
	}
	if record.SuspendPending {
		if _, err := e.store.CompleteSuspend(ctx, record.Assignment.ID, record.Version); err != nil {
			return fmt.Errorf("complete suspended teardown: %w", err)
		}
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
// sysbox's own reported conditions verbatim.
//
// Nothing is invented in either case. Conditions are owned by sysbox, and a
// fabricated entry would leave the append-only ledger unable to distinguish
// what sysbox said from what CyberField made up. When no topology was observed
// the absence is itself the diagnosis, recorded as Observed=false with
// FromPhase "gone"; when one was observed but reported no conditions, that is
// simply what sysbox had to say.
func conditionsSnapshot(observed *campaign.TopologyStatus) (bool, []campaign.Condition) {
	if observed == nil {
		return false, nil
	}
	return true, observed.Conditions
}

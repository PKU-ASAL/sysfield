package reconcile

import (
	"context"
	"fmt"
	"strconv"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/canary"
)

// executor turns one campaign.Action into port calls. It is the only place
// in this package that touches TopologyActuator or AssignmentStore's Commit
// methods; Loop itself only decides which action to run.
type executor struct {
	store     AssignmentStore
	actuator  TopologyActuator
	events    EventAppender
	clock     Clock
	masterKey []byte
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
		return "", e.create(ctx, record, currentName)

	case campaign.ActionRebuild:
		return e.rebuild(ctx, record, action, currentName)

	case campaign.ActionCommitReady:
		return "", e.commitReady(ctx, record, observed)

	case campaign.ActionCommitFailed:
		return "", e.commitFailed(ctx, record, action, observed)

	case campaign.ActionDestroy:
		return "", e.destroyArchived(ctx, record, currentName)

	default:
		return "", fmt.Errorf("reconcile: unknown action kind %q", action.Kind)
	}
}

// create applies the topology for the first time this generation. Apply is
// an upsert over a deterministic name (see TopologyActuator's doc), so this
// needs no "does it already exist" check: two racing loops both calling
// create just upsert the same name twice.
func (e *executor) create(ctx context.Context, record AssignmentRecord, name string) error {
	if err := e.actuator.Apply(ctx, name, record.Assignment.SysboxRevision, e.applyInputs(record)); err != nil {
		return fmt.Errorf("apply: %w", err)
	}
	if err := e.events.Append(ctx, NewCreatedEvent(record.Assignment.ID, e.clock.Now())); err != nil {
		return fmt.Errorf("append created event: %w", err)
	}
	return nil
}

// applyInputs builds the sensitive inputs map for one assignment's apply. The
// canary plaintext is never stored, so it is re-derived here from
// (masterKey, assignmentID) via canary.DeriveValue — the deterministic
// strategy whose whole point is that the reconciler can reproduce the value
// at apply time without anyone persisting it. An assignment whose scenario
// declared no canary variable gets an empty map, which is a legitimate apply.
func (e *executor) applyInputs(record AssignmentRecord) map[string]string {
	// team_index is always injected — every assignment needs its own subnet so
	// two teams' environments never collide — and it is derived, never stored,
	// exactly like the canary below. The scenario HCL places it into a base CIDR
	// via cidrsubnet(base, 8, team_index).
	inputs := map[string]string{
		"team_index": strconv.Itoa(campaign.DeriveTeamIndex(record.Assignment.ID)),
	}
	if record.Assignment.CanaryVariable != "" {
		inputs[record.Assignment.CanaryVariable] = string(canary.DeriveValue(e.masterKey, record.Assignment.ID))
	}
	return inputs
}

// rebuild destroys the assignment's current generation, then advances the
// assignment to the next generation via CommitRebuild's optimistic version
// check. Destroy runs unconditionally before the CAS attempt: it is
// idempotent (sysbox accepts a destroy of a topology that is already gone),
// so a racing loop that ends up losing the CAS has done nothing worse than a
// redundant destroy call — it never touches the assignment store, and it
// never applies the next generation.
func (e *executor) rebuild(ctx context.Context, record AssignmentRecord, action campaign.Action, currentName string) (string, error) {
	if err := e.actuator.Destroy(ctx, currentName); err != nil {
		return "", fmt.Errorf("destroy current generation: %w", err)
	}

	ok, err := e.store.CommitRebuild(ctx, record.Assignment.ID, record.Version, action.NextGeneration)
	if err != nil {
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
	if err := e.actuator.Apply(ctx, nextName, record.Assignment.SysboxRevision, e.applyInputs(record)); err != nil {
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

	ok, err := e.store.CommitFailed(detached, record.Assignment.ID, record.Version, action.FailureClass, action.FailureMessage)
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

// destroyArchived releases the topology of an assignment whose campaign has
// archived, then marks the assignment destroyed. The destroyed outcome is the
// one terminal outcome that may overwrite ready/failed (archiving outranks
// convergence), so CommitDestroyed guards only on the version CAS — not on
// outcome IS NULL — and returns ok=false when another loop already wrote it.
func (e *executor) destroyArchived(ctx context.Context, record AssignmentRecord, name string) error {
	if err := e.actuator.Destroy(ctx, name); err != nil {
		return fmt.Errorf("destroy archived topology: %w", err)
	}
	// Destroy releases resources but leaves sysbox's workspace metadata behind
	// (has_hcl/has_state stay true). A fully-archived assignment must delete
	// that metadata too, so the archive cleanup leaves no cf-* residue. Delete
	// runs before CommitDestroyed: if it fails, the assignment is not yet
	// marked destroyed and the next round retries — both Destroy and Delete are
	// idempotent. If it ran after, a Delete failure would be invisible forever,
	// because decideArchived sees OutcomeDestroyed and never destroys again.
	if err := e.actuator.Delete(ctx, name); err != nil {
		return fmt.Errorf("delete archived topology metadata: %w", err)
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

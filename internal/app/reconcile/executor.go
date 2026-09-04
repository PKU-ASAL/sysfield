package reconcile

import (
	"context"
	"fmt"
	"time"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// executor turns one campaign.Action into port calls. It is the only place
// in this package that touches TopologyActuator or AssignmentStore's Commit
// methods; Loop itself only decides which action to run.
type executor struct {
	store    AssignmentStore
	actuator TopologyActuator
	events   EventAppender
	clock    Clock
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
	if err := e.actuator.Apply(ctx, name, record.Assignment.ScenarioRevisionID, map[string]string{}); err != nil {
		return fmt.Errorf("apply: %w", err)
	}
	if err := e.events.Append(ctx, NewCreatedEvent(record.Assignment.ID, e.clock.Now())); err != nil {
		return fmt.Errorf("append created event: %w", err)
	}
	return nil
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
	if err := e.actuator.Apply(ctx, nextName, record.Assignment.ScenarioRevisionID, map[string]string{}); err != nil {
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
// as commitReady. The event it builds always carries a non-empty conditions
// snapshot — see conditionsSnapshot — which is what keeps
// NewFailureEvent's ErrEmptyConditionsSnapshot guard from ever firing here.
func (e *executor) commitFailed(ctx context.Context, record AssignmentRecord, action campaign.Action, observed *campaign.TopologyStatus) error {
	detached := context.WithoutCancel(ctx)

	ok, err := e.store.CommitFailed(detached, record.Assignment.ID, record.Version, action.FailureClass, action.FailureMessage)
	if err != nil {
		return fmt.Errorf("commit failed: %w", err)
	}
	if !ok {
		return nil
	}

	occurredAt := e.clock.Now()
	event, err := NewFailureEvent(
		record.Assignment.ID, occurredAt, phaseOf(observed),
		action.FailureClass, action.FailureMessage, conditionsSnapshot(observed, occurredAt))
	if err != nil {
		// conditionsSnapshot never returns an empty slice, so
		// ErrEmptyConditionsSnapshot cannot actually fire here; this branch
		// only guards against that invariant ever silently breaking.
		return fmt.Errorf("build failure event: %w", err)
	}
	if err := e.events.Append(detached, event); err != nil {
		return fmt.Errorf("append failure event: %w", err)
	}
	return nil
}

// destroyArchived releases the topology of an assignment whose campaign has
// archived. There is no store write here — a terminal assignment's Outcome
// never changes again — so there is nothing for a version CAS to protect;
// Destroy's own idempotence is what keeps two racing loops from causing harm.
func (e *executor) destroyArchived(ctx context.Context, record AssignmentRecord, name string) error {
	if err := e.actuator.Destroy(ctx, name); err != nil {
		return fmt.Errorf("destroy archived topology: %w", err)
	}

	fromPhase := ""
	if record.Assignment.Outcome != nil {
		fromPhase = string(*record.Assignment.Outcome)
	}
	if err := e.events.Append(ctx, NewDestroyedEvent(record.Assignment.ID, e.clock.Now(), fromPhase)); err != nil {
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

// conditionsSnapshot returns observed's own conditions when it reported any,
// or a single synthetic condition describing "there was nothing to observe"
// when it did not. Two cases reach the "did not" branch: the topology never
// existed at all (Observed == nil, e.g. a timeout that fires before the
// first create ever lands), or sysbox reported it with an empty Conditions
// slice. NewFailureEvent refuses an empty slice outright — see
// ErrEmptyConditionsSnapshot — specifically because a past incident left ten
// hours of a stuck competition with zero diagnostic information; this
// function is what keeps that refusal from ever being reachable from the
// timeout path.
func conditionsSnapshot(observed *campaign.TopologyStatus, now time.Time) []campaign.Condition {
	if observed != nil && len(observed.Conditions) > 0 {
		return observed.Conditions
	}
	return []campaign.Condition{{
		Type:       campaign.ConditionProvisioned,
		Status:     campaign.ConditionUnknown,
		ObservedAt: now,
		Reason:     "NoObservation",
		Message:    "no topology was observed before the ready deadline",
	}}
}

// Package reconcile is the convergence loop: it turns campaign.Decide, a pure
// function, into something that actually converges. Per docs/concepts/architecture.md
// 第五节, this package knows what to do but not how to speak any protocol —
// it may import internal/core/... and the standard library, nothing else. A
// later adapter task supplies concrete implementations of the ports declared
// here.
package reconcile

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// ActorReconciler is the only actor this package ever writes to the event
// ledger's actor column; "admin" and "gateway" belong to other layers.
const ActorReconciler = "reconciler"

// ErrUninformativeFailure guards the lesson docs/concepts/architecture.md 学费清单
// names explicitly: a past incident left a competition stuck for ten hours
// with failure_class and failure_message both NULL and zero worker log lines,
// so nobody could say why. Those two fields are the ones sysfield itself
// writes, so they are the ones it can actually guarantee. NewFailureEvent is
// the only way to produce a failure Event and it refuses to build one without
// both.
var ErrUninformativeFailure = errors.New("reconcile: failure event requires both a class and a message")

// ErrFabricatedConditions rejects the opposite mistake: claiming no topology
// was observed while supplying conditions anyway. Conditions are owned by
// the runtime and copied verbatim; the ledger is append-only, so a row that mixed
// the runtime's report with sysfield's invention could never be disentangled.
var ErrFabricatedConditions = errors.New("reconcile: conditions supplied for an unobserved topology")

// Event is one append-only row of the assignment_events ledger described in
// docs/concepts/architecture.md 第三节. It is a plain struct so a port implementation
// can read every field directly; what keeps a failure event honest is that the
// only constructor able to set Reason to a FailureClass is NewFailureEvent,
// which validates before returning.
type Event struct {
	AssignmentID string
	OccurredAt   time.Time
	Actor        string
	FromPhase    string
	ToPhase      string
	Reason       string
	Message      string

	// Conditions is the runtime's own reported state, copied verbatim, and may be
	// empty when the runtime reported none. sysfield never writes a condition of
	// its own invention here: conditions are owned by the runtime, and a fabricated
	// entry would make the ledger unable to distinguish "the runtime reported this"
	// from "we made it up" — permanently, since the table is append-only.
	Conditions []campaign.Condition

	// Observed records whether any topology status existed at all. False means
	// none did — a deadline firing before the first apply landed, say — which
	// is itself the diagnosis and is recorded as a fact rather than papered
	// over with a synthetic condition. FromPhase carries "gone" in that case.
	Observed bool
}

// NewFailureEvent builds the event for a terminal failed outcome.
//
// class and message must both be present: their absence is precisely the
// defect docs/concepts/architecture.md's 学费清单 warns about, and unlike the runtime's
// conditions they are fields sysfield itself controls. conditions may be
// empty — the runtime does not always have any to report — but supplying them
// while claiming nothing was observed is a contradiction and is rejected.
func NewFailureEvent(
	assignmentID string,
	occurredAt time.Time,
	fromPhase string,
	class campaign.FailureClass,
	message string,
	observed bool,
	conditions []campaign.Condition,
) (Event, error) {
	if class == "" || strings.TrimSpace(message) == "" {
		return Event{}, fmt.Errorf("%w: assignment %s (class=%q, message=%q)",
			ErrUninformativeFailure, assignmentID, class, message)
	}
	if !observed && len(conditions) > 0 {
		return Event{}, fmt.Errorf("%w: assignment %s (%d conditions)",
			ErrFabricatedConditions, assignmentID, len(conditions))
	}
	snapshot := make([]campaign.Condition, len(conditions))
	copy(snapshot, conditions)

	return Event{
		AssignmentID: assignmentID,
		OccurredAt:   occurredAt,
		Actor:        ActorReconciler,
		FromPhase:    fromPhase,
		ToPhase:      "failed",
		Reason:       string(class),
		Message:      message,
		Conditions:   snapshot,
		Observed:     observed,
	}, nil
}

// NewReadyEvent builds the event for a terminal ready outcome. Readiness
// carries no failure information, so it needs no conditions snapshot.
func NewReadyEvent(assignmentID string, occurredAt time.Time, fromPhase string) Event {
	return Event{
		AssignmentID: assignmentID,
		OccurredAt:   occurredAt,
		Actor:        ActorReconciler,
		FromPhase:    fromPhase,
		ToPhase:      "ready",
		Reason:       "converged",
	}
}

// NewCreatedEvent builds the event for the first apply of a generation.
func NewCreatedEvent(assignmentID string, occurredAt time.Time) Event {
	return Event{
		AssignmentID: assignmentID,
		OccurredAt:   occurredAt,
		Actor:        ActorReconciler,
		FromPhase:    "gone",
		ToPhase:      "converging",
		Reason:       "create",
	}
}

// NewDiagnosticEvent records a transient apply/provision/assert failure without
// prematurely making the assignment terminal. The raw error remains in Loki;
// this row carries only a bounded summary and classification.
func NewDiagnosticEvent(assignmentID string, occurredAt time.Time, phase, reason, message string, observed bool, conditions []campaign.Condition) Event {
	return Event{AssignmentID: assignmentID, OccurredAt: occurredAt, Actor: ActorReconciler, FromPhase: phase, ToPhase: phase, Reason: reason, Message: message, Observed: observed, Conditions: conditions}
}

// NewRebuildEvent records the committed generation claim before any external
// teardown or apply begins. It does not claim that runtime work has completed.
func NewRebuildEvent(assignmentID string, occurredAt time.Time, nextGeneration int) Event {
	return Event{
		AssignmentID: assignmentID,
		OccurredAt:   occurredAt,
		Actor:        ActorReconciler,
		FromPhase:    "failed",
		ToPhase:      "converging",
		Reason:       "rebuild",
		Message:      fmt.Sprintf("claimed generation %d for rebuild", nextGeneration),
	}
}

// NewDestroyedEvent builds the event for releasing a terminal assignment's
// topology once its campaign archives. fromPhase names the outcome being
// archived ("ready" or "failed") — a terminal assignment reaches this either
// way, so the caller supplies it rather than the constructor guessing.
// NewDestroyedEvent records terminal cleanup. absentRelease marks a cleanup
// that relied on an authoritative absence (no workspace, state, run or
// placement) instead of a provider-confirmed destroy run. It describes the
// evidence used, not whether the environment was ever created.
func NewDestroyedEvent(assignmentID string, occurredAt time.Time, fromPhase string, absentRelease bool) Event {
	reason := "archive_cleanup"
	if absentRelease {
		reason = "archive_cleanup_absent"
	}
	return Event{
		AssignmentID: assignmentID,
		OccurredAt:   occurredAt,
		Actor:        ActorReconciler,
		FromPhase:    fromPhase,
		ToPhase:      "archived",
		Reason:       reason,
	}
}

// Package reconcile is the convergence loop: it turns campaign.Decide, a pure
// function, into something that actually converges. Per docs/architecture.md
// 第五节, this package knows what to do but not how to speak any protocol —
// it may import internal/core/... and the standard library, nothing else. A
// later adapter task supplies concrete implementations of the ports declared
// here.
package reconcile

import (
	"errors"
	"fmt"
	"time"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// ActorReconciler is the only actor this package ever writes to the event
// ledger's actor column; "admin" and "gateway" belong to other layers.
const ActorReconciler = "reconciler"

// ErrEmptyConditionsSnapshot guards the lesson docs/architecture.md 学费清单
// names explicitly: a past incident left failure_class and failure_message
// NULL for ten hours with zero diagnostic information. NewFailureEvent is the
// only way to produce a failure Event, and it refuses to produce one without
// a non-empty conditions snapshot, so recording a failure with none is
// structurally hard rather than merely discouraged by convention.
var ErrEmptyConditionsSnapshot = errors.New("reconcile: failure event requires a non-empty conditions snapshot")

// Event is one append-only row of the assignment_events ledger described in
// docs/architecture.md 第三节. It is a plain struct so a port implementation
// can read every field directly; what keeps a failure event honest is that
// the only constructor able to set Reason to a FailureClass is
// NewFailureEvent, which validates its Conditions argument before returning.
type Event struct {
	AssignmentID string
	OccurredAt   time.Time
	Actor        string
	FromPhase    string
	ToPhase      string
	Reason       string
	Message      string
	Conditions   []campaign.Condition
}

// NewFailureEvent builds the event for a terminal failed outcome. conditions
// must be non-empty: it is the last observed state, and its absence is
// exactly the defect docs/architecture.md's 学费清单 warns about. Passing nil
// or an empty slice returns ErrEmptyConditionsSnapshot instead of silently
// persisting an uninformative row.
func NewFailureEvent(
	assignmentID string,
	occurredAt time.Time,
	fromPhase string,
	class campaign.FailureClass,
	message string,
	conditions []campaign.Condition,
) (Event, error) {
	if len(conditions) == 0 {
		return Event{}, fmt.Errorf("%w: assignment %s", ErrEmptyConditionsSnapshot, assignmentID)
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

// NewRebuildEvent builds the event for a destroy-and-recreate cycle. Its
// message names the new generation, since that number is the only trace of
// how many times this assignment has been rebuilt.
func NewRebuildEvent(assignmentID string, occurredAt time.Time, nextGeneration int) Event {
	return Event{
		AssignmentID: assignmentID,
		OccurredAt:   occurredAt,
		Actor:        ActorReconciler,
		FromPhase:    "failed",
		ToPhase:      "converging",
		Reason:       "rebuild",
		Message:      fmt.Sprintf("destroyed and rebuilding at generation %d", nextGeneration),
	}
}

// NewDestroyedEvent builds the event for releasing a terminal assignment's
// topology once its campaign archives. fromPhase names the outcome being
// archived ("ready" or "failed") — a terminal assignment reaches this either
// way, so the caller supplies it rather than the constructor guessing.
func NewDestroyedEvent(assignmentID string, occurredAt time.Time, fromPhase string) Event {
	return Event{
		AssignmentID: assignmentID,
		OccurredAt:   occurredAt,
		Actor:        ActorReconciler,
		FromPhase:    fromPhase,
		ToPhase:      "archived",
		Reason:       "archive_cleanup",
	}
}

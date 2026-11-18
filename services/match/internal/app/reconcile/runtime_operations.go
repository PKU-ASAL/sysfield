package reconcile

import (
	"context"
	"errors"
	"fmt"
	"time"
)

type RuntimeOperationIntent string

const (
	RuntimeIntentApply   RuntimeOperationIntent = "apply"
	RuntimeIntentRebuild RuntimeOperationIntent = "rebuild"
	RuntimeIntentDestroy RuntimeOperationIntent = "destroy"
	RuntimeIntentSuspend RuntimeOperationIntent = "suspend"
	RuntimeIntentArchive RuntimeOperationIntent = "archive"
)

type RuntimeOperationStatus string

const (
	RuntimeStatusBlocked     RuntimeOperationStatus = "blocked"
	RuntimeStatusHandedOff   RuntimeOperationStatus = "handed_off"
	RuntimeStatusApplyFailed RuntimeOperationStatus = "apply_failed"
	RuntimeStatusResupply    RuntimeOperationStatus = "resupply"
	RuntimeStatusPending     RuntimeOperationStatus = "pending"
	RuntimeStatusSubmitted   RuntimeOperationStatus = "submitted"
	RuntimeStatusRunning     RuntimeOperationStatus = "running"
	RuntimeStatusDestroyed   RuntimeOperationStatus = "destroyed"
	RuntimeStatusDeleting    RuntimeOperationStatus = "deleting"
	RuntimeStatusSucceeded   RuntimeOperationStatus = "succeeded"
	RuntimeStatusFailed      RuntimeOperationStatus = "failed"
)

var ErrRuntimeOperationConflict = errors.New("runtime operation version or identity conflict")

type RuntimeOperation struct {
	ID, AssignmentID, Topology, OperationKey, ExternalRef, LastError string
	// ErrorClass is the runtime's behavior contract for LastError:
	// retryable, terminal, unknown or needs_operator. Diagnosis reads it; it
	// never authorizes a retry or a release on its own.
	ErrorClass           string
	Revision, InputDigest string
	Deadline                                                         time.Time
	Generation                                                       int
	Attempts                                                         int
	// Retry counts earlier attempts of the same release intent that failed on
	// their worker. Each attempt is its own row with its own operation key.
	Retry                   int
	NextAttemptAt           time.Time
	IntentRevision, Version int64
	Intent                  RuntimeOperationIntent
	Status                  RuntimeOperationStatus
}

// Revision identifies a durable business intent, not a polling attempt.
func RuntimeOperationKey(assignment string, generation int, intent RuntimeOperationIntent, revision int64) string {
	return fmt.Sprintf("%s:%s:%d:%d", intent, assignment, generation, revision)
}

// ReleaseAttemptKey is the provider-facing identity of one attempt at a
// release intent. The first attempt keeps the intent's own key. A later one
// needs a new key: the provider answers a key it has seen with the run it
// already holds, and that run failed.
func ReleaseAttemptKey(assignment string, generation int, intent RuntimeOperationIntent, revision int64, retry int) string {
	key := RuntimeOperationKey(assignment, generation, intent, revision)
	if retry == 0 {
		return key
	}
	return fmt.Sprintf("%s:retry-%d", key, retry)
}

// ReleaseRetryDelay is how long a failed release waits before attempt number
// retry is submitted. It starts short, because a contestant may be waiting on
// a reset, and settles at ten minutes so that a release that keeps failing
// neither floods its worker nor is ever given up on.
func ReleaseRetryDelay(retry int) time.Duration {
	const first, limit = 30 * time.Second, 10 * time.Minute
	if retry < 1 {
		retry = 1
	}
	if retry > 6 {
		return limit
	}
	if delay := first << (retry - 1); delay < limit {
		return delay
	}
	return limit
}

type RuntimeOperationStore interface {
	Ensure(context.Context, string, int, RuntimeOperationIntent, string, int64) (RuntimeOperation, error)
	Load(context.Context, string) (RuntimeOperation, error)
	FindUnfinished(context.Context, string) (*RuntimeOperation, error)
	// FindLatest returns the newest business intent for a topology, breaking
	// same-revision ties by creation order. Row updates do not change this order.
	FindLatest(context.Context, string) (*RuntimeOperation, error)
	RecordRetry(context.Context, RuntimeOperation, string) error
	Transition(context.Context, RuntimeOperation, RuntimeOperationStatus, string, string, string) error
	// ResolveAbsentRelease settles a pending/failed archive/suspend/destroy
	// intent without a recorded run after explicit catalog absence was verified.
	// It is not a retry path and never applies to apply/rebuild.
	ResolveAbsentRelease(context.Context, RuntimeOperation) error
	// RetryFailedRelease atomically hands a failed release intent to a new
	// attempt: the failed row keeps its run reference and error as history and
	// gives up the topology, and a pending row with the next attempt's key
	// takes it. It applies to no other status and never to an apply.
	RetryFailedRelease(context.Context, RuntimeOperation) (RuntimeOperation, error)
}
type RuntimeOperationExecutor struct {
	store   RuntimeOperationStore
	runtime DestroyRuntime
	cleanup CleanupRuntime
}

func NewRuntimeOperationExecutor(store RuntimeOperationStore, runtime DestroyRuntime, cleanup CleanupRuntime) *RuntimeOperationExecutor {
	return &RuntimeOperationExecutor{store, runtime, cleanup}
}

// Step performs at most one external request. Callers must serialize execution
// for a resource; CAS prevents stale commits but cannot fence external effects.
func (e *RuntimeOperationExecutor) Step(ctx context.Context, id string) (stepErr error) {
	op, err := e.store.Load(ctx, id)
	if err != nil {
		return err
	}
	if op.NextAttemptAt.After(time.Now()) {
		return nil
	}
	// Only local phase codes are persisted. Provider messages may contain secrets.
	defer func() {
		if stepErr != nil && op.Status != RuntimeStatusFailed {
			detached, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			code := "step_" + string(op.Status) + "_unconfirmed"
			if errors.Is(stepErr, context.Canceled) || errors.Is(stepErr, context.DeadlineExceeded) {
				code = "request_interrupted"
			}
			if retryErr := e.store.RecordRetry(detached, op, code); retryErr != nil && !errors.Is(retryErr, ErrRuntimeOperationConflict) {
				stepErr = errors.Join(stepErr, retryErr)
			}
		}
	}()
	if op.Status == RuntimeStatusSucceeded {
		return nil
	}
	if e.cleanup == nil || e.runtime == nil {
		return errors.New("runtime operation requires destroy and cleanup ports")
	}
	switch op.Status {
	case RuntimeStatusPending:
		receipt, err := e.runtime.SubmitDestroy(ctx, DestroyRequest{Topology: op.Topology, OperationKey: op.OperationKey})
		if err != nil {
			return err
		}
		if receipt.ExternalRef == "" {
			return errors.New("empty destroy receipt")
		}
		return e.store.Transition(ctx, op, RuntimeStatusSubmitted, receipt.ExternalRef, "", "")
	case RuntimeStatusSubmitted, RuntimeStatusRunning:
		observed, err := e.runtime.ObserveOperation(ctx, op.ExternalRef, op.Topology, op.OperationKey)
		if err != nil {
			return err
		}
		if observed.ExternalRef != op.ExternalRef || observed.Topology != op.Topology || observed.OperationKey != op.OperationKey {
			return errors.New("runtime observation identity mismatch")
		}
		switch observed.State {
		case OperationStateSubmitted:
			return e.store.RecordRetry(ctx, op, "provider_pending")
		case OperationStateRunning:
			return e.store.Transition(ctx, op, RuntimeStatusRunning, op.ExternalRef, "", "")
		case OperationStateSucceeded:
			return e.store.Transition(ctx, op, RuntimeStatusDestroyed, op.ExternalRef, "", "")
		case OperationStateFailed, OperationStateCancelled:
			return e.store.Transition(ctx, op, RuntimeStatusFailed, op.ExternalRef, runtimeFailureCode(observed), runtimeErrorClass(observed))
		default:
			return errors.New("unknown runtime observation")
		}
	case RuntimeStatusDestroyed:
		resources, err := e.cleanup.InspectResources(ctx, op.Topology)
		if err != nil {
			return err
		}
		if len(resources) != 0 {
			return errors.New("runtime resources remain")
		}
		return e.store.Transition(ctx, op, RuntimeStatusDeleting, op.ExternalRef, "", "")
	case RuntimeStatusDeleting:
		// Durable deleting records verified completion and empty inventory. A lost
		// delete response can therefore replay metadata deletion without treating a
		// subsequent inventory 404 as proof of released resources.
		if err := e.cleanup.DeleteMetadata(ctx, op.Topology); err != nil {
			return err
		}
		return e.store.Transition(ctx, op, RuntimeStatusSucceeded, op.ExternalRef, "", "")
	case RuntimeStatusFailed:
		// A failed release still owns its topology, and nothing else will
		// free it. First ask the worker: an operator may have destroyed the
		// topology there, which leaves a current cleanup receipt. Otherwise
		// submit the release again once its backoff has passed. Destroy is
		// idempotent on the worker, so a repeat cannot damage anything.
		if resources, err := e.cleanup.InspectResources(ctx, op.Topology); err == nil && len(resources) == 0 && op.ExternalRef != "" {
			return e.store.Transition(ctx, op, RuntimeStatusDeleting, op.ExternalRef, "", "")
		}
		// NextAttemptAt of a failed row is the time it failed: no retry is
		// recorded against a failed row.
		if time.Now().Before(op.NextAttemptAt.Add(ReleaseRetryDelay(op.Retry + 1))) {
			return nil
		}
		_, err := e.store.RetryFailedRelease(ctx, op)
		return err
	default:
		return errors.New("invalid runtime operation step")
	}
}

// ValidRuntimeTransition is shared by stores so direct callers cannot bypass
// execution phases. A failed release moves on only when its worker reports
// the topology released; a further attempt is a new row, not a transition.
func ValidRuntimeTransition(from, to RuntimeOperationStatus) bool {
	switch from {
	case RuntimeStatusPending:
		return to == RuntimeStatusSubmitted
	case RuntimeStatusSubmitted, RuntimeStatusRunning:
		return to == RuntimeStatusRunning || to == RuntimeStatusDestroyed || to == RuntimeStatusFailed
	case RuntimeStatusDestroyed:
		return to == RuntimeStatusDeleting
	case RuntimeStatusDeleting:
		return to == RuntimeStatusSucceeded
	case RuntimeStatusFailed:
		return to == RuntimeStatusDeleting
	}
	return false
}

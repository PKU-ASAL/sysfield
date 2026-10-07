package reconcile

import (
	"context"
	"fmt"
)

type RuntimeOperationIntent string

const (
	RuntimeIntentDestroy RuntimeOperationIntent = "destroy"
	RuntimeIntentSuspend RuntimeOperationIntent = "suspend"
	RuntimeIntentArchive RuntimeOperationIntent = "archive"
)

type RuntimeOperationStatus string

const (
	RuntimeStatusPending   RuntimeOperationStatus = "pending"
	RuntimeStatusSubmitted RuntimeOperationStatus = "submitted"
	RuntimeStatusRunning   RuntimeOperationStatus = "running"
	RuntimeStatusSucceeded RuntimeOperationStatus = "succeeded"
	RuntimeStatusFailed    RuntimeOperationStatus = "failed"
)

type RuntimeOperation struct {
	ID, AssignmentID, Topology, OperationKey, ExternalRef, LastError string
	Generation                                                       int
	Intent                                                           RuntimeOperationIntent
	Status                                                           RuntimeOperationStatus
}

// RuntimeOperationKey is deterministic and contains no sensitive runtime input.
func RuntimeOperationKey(assignmentID string, generation int, intent RuntimeOperationIntent) string {
	return fmt.Sprintf("%s:%s:%d", intent, assignmentID, generation)
}

type RuntimeOperationStore interface {
	Ensure(context.Context, string, int, RuntimeOperationIntent, string) (RuntimeOperation, error)
	Load(context.Context, string) (RuntimeOperation, error)
	Submitted(context.Context, string, string) error
	Observed(context.Context, string, RuntimeOperationStatus, string) error
	Retry(context.Context, string, string) error
}

// RuntimeOperationExecutor advances exactly one durable operation step. It is
// deliberately independent of Loop scheduling; R6 can call Step after a
// process restart and receive the same operation key and external reference.
type RuntimeOperationExecutor struct {
	store   RuntimeOperationStore
	runtime DestroyRuntime
	cleanup CleanupRuntime
}

func NewRuntimeOperationExecutor(store RuntimeOperationStore, runtime DestroyRuntime, cleanup CleanupRuntime) *RuntimeOperationExecutor {
	return &RuntimeOperationExecutor{store: store, runtime: runtime, cleanup: cleanup}
}

func (e *RuntimeOperationExecutor) Step(ctx context.Context, id string) error {
	op, err := e.store.Load(ctx, id)
	if err != nil {
		return err
	}
	if op.Status == RuntimeStatusSucceeded {
		return nil
	}
	if op.ExternalRef == "" {
		receipt, submitErr := e.runtime.SubmitDestroy(ctx, DestroyRequest{Topology: op.Topology, OperationKey: op.OperationKey})
		if submitErr != nil {
			_ = e.store.Retry(ctx, id, submitErr.Error())
			return fmt.Errorf("submit runtime operation: %w", submitErr)
		}
		if receipt.ExternalRef == "" {
			return fmt.Errorf("submit runtime operation: empty external reference")
		}
		if err := e.store.Submitted(ctx, id, receipt.ExternalRef); err != nil {
			return err
		}
		op.ExternalRef = receipt.ExternalRef
	}
	observation, err := e.runtime.ObserveOperation(ctx, op.ExternalRef, op.Topology, op.OperationKey)
	if err != nil {
		_ = e.store.Retry(ctx, id, err.Error())
		return fmt.Errorf("observe runtime operation: %w", err)
	}
	switch observation.State {
	case OperationStateSubmitted, OperationStateRunning:
		status := RuntimeStatusSubmitted
		if observation.State == OperationStateRunning {
			status = RuntimeStatusRunning
		}
		return e.store.Observed(ctx, id, status, observation.Error)
	case OperationStateFailed, OperationStateCancelled:
		_ = e.store.Observed(ctx, id, RuntimeStatusFailed, observation.Error)
		return fmt.Errorf("runtime operation failed: %s", observation.Error)
	case OperationStateSucceeded:
		if e.cleanup == nil {
			return e.store.Observed(ctx, id, RuntimeStatusSucceeded, "")
		}
		resources, err := e.cleanup.InspectResources(ctx, op.Topology)
		if err != nil {
			_ = e.store.Retry(ctx, id, err.Error())
			return fmt.Errorf("inspect runtime resources: %w", err)
		}
		if len(resources) != 0 {
			return fmt.Errorf("runtime operation succeeded but %d resources remain", len(resources))
		}
		// Suspension releases runtime resources but preserves the workspace
		// generation and subnet for reactivation. Archive/destroy cleanup may
		// delete metadata only after the empty inventory check above.
		if op.Intent == RuntimeIntentSuspend {
			return e.store.Observed(ctx, id, RuntimeStatusSucceeded, "")
		}
		if err := e.cleanup.DeleteMetadata(ctx, op.Topology); err != nil {
			_ = e.store.Retry(ctx, id, err.Error())
			return fmt.Errorf("delete runtime metadata: %w", err)
		}
		return e.store.Observed(ctx, id, RuntimeStatusSucceeded, "")
	default:
		return fmt.Errorf("runtime operation has unknown provider state %q", observation.State)
	}
}

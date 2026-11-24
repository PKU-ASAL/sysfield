package reconcile

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/placement"
)

var ErrApplyPayloadConflict = errors.New("immutable apply payload conflict")

// ErrApplyAdmissionRefused reports a worker that would not admit the run now
// (for example because its resources are fully committed). The worker created
// nothing before refusing, so the same key and payload may be submitted again
// once it can take the work; this is never an operator-visible defect by
// itself.
var ErrApplyAdmissionRefused = errors.New("worker refused admission")

// Placer records which execution host a topology runs on. It is idempotent:
// once a topology is placed, every later call returns the same worker. With no
// eligible host it returns placement.ErrNoEligibleWorker and nothing is sent.
type Placer interface {
	// revision and inputs are what the Apply will carry, so the runtimes can be asked about this very environment.
	Place(ctx context.Context, assignmentID, topology, revision string, inputs map[string]string) (string, error)
}

type ApplyOperationStore interface {
	RuntimeOperationStore
	FindByOperationKey(context.Context, string) (*RuntimeOperation, error)
	HandoffFailedApply(context.Context, RuntimeOperation, RuntimeOperationIntent, int64) (RuntimeOperation, error)
	EnsureApply(context.Context, string, int, string, int64, string, string, time.Time) (RuntimeOperation, error)
}
type ApplyInputsProvider func(context.Context, RuntimeOperation) (map[string]string, error)

// ApplyInputDigest is deterministic across map iteration order and contains no
// plaintext. Generated flag inputs must have high entropy; this is not a KDF.
func ApplyInputDigest(inputs map[string]string) string {
	if inputs == nil {
		inputs = map[string]string{}
	}
	raw, _ := json.Marshal(inputs)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

type ApplyOperationExecutor struct {
	store   ApplyOperationStore
	runtime ApplyRuntime
	inputs  ApplyInputsProvider
	placer  Placer
}

func NewApplyOperationExecutor(s ApplyOperationStore, r ApplyRuntime, p ApplyInputsProvider) *ApplyOperationExecutor {
	return &ApplyOperationExecutor{store: s, runtime: r, inputs: p}
}

// WithPlacement makes the worker part of what an apply fixes before it is
// submitted. Without it the runtime has a single execution host.
func (e *ApplyOperationExecutor) WithPlacement(placer Placer) *ApplyOperationExecutor {
	e.placer = placer
	return e
}

// Step issues at most one request. Unknown outcomes never authorize a new key.
// Resupply rehydrates a restarted single runtime API using that same receipt.
func (e *ApplyOperationExecutor) Step(ctx context.Context, id string) (stepErr error) {
	op, err := e.store.Load(ctx, id)
	if err != nil {
		return err
	}
	if op.Intent != RuntimeIntentApply {
		return errors.New("not an apply operation")
	}
	if op.Status == RuntimeStatusSucceeded || op.Status == RuntimeStatusApplyFailed || op.Status == RuntimeStatusHandedOff || op.Status == RuntimeStatusBlocked {
		return nil
	}
	if op.NextAttemptAt.After(time.Now()) {
		return nil
	}
	defer func() {
		if stepErr != nil {
			bounded, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer cancel()
			code := "request_interrupted"
			if errors.Is(stepErr, placement.ErrNoEligibleWorker) {
				code = "placement_unavailable"
			}
			if retryErr := e.store.RecordRetry(bounded, op, code); retryErr != nil && !errors.Is(retryErr, ErrRuntimeOperationConflict) {
				stepErr = errors.Join(stepErr, retryErr)
			}
		}
	}()
	if e.runtime == nil || e.inputs == nil {
		return errors.New("apply runtime and input provider required")
	}
	switch op.Status {
	case RuntimeStatusPending, RuntimeStatusResupply:
		inputs, err := e.inputs(ctx, op)
		if err != nil {
			return err
		}
		if ApplyInputDigest(inputs) != op.InputDigest {
			return errors.New("apply input identity mismatch")
		}
		// The worker goes on record before any host can receive the request, so
		// an unknown outcome is retried against the same host.
		if e.placer != nil {
			if _, err := e.placer.Place(ctx, op.AssignmentID, op.Topology, op.Revision, inputs); err != nil {
				return err
			}
		}
		receipt, err := e.runtime.SubmitApply(ctx, ApplyRequest{Topology: op.Topology, OperationKey: op.OperationKey, Revision: op.Revision, Deadline: op.Deadline, Inputs: inputs})
		if errors.Is(err, ErrApplyAdmissionRefused) {
			// Nothing was created on the worker, so the immutable request is
			// retried unchanged. Capacity may free up (an earlier generation
			// is still being released) and the readiness deadline still
			// bounds the wait.
			return e.store.RecordRetry(ctx, op, "worker_admission_refused")
		}
		if errors.Is(err, ErrApplyPayloadConflict) {
			return e.store.Transition(ctx, op, RuntimeStatusBlocked, op.ExternalRef, "apply_payload_conflict", "")
		}
		if err != nil {
			return err
		}
		if receipt.ExternalRef == "" || (op.ExternalRef != "" && receipt.ExternalRef != op.ExternalRef) {
			return errors.New("apply receipt identity mismatch")
		}
		return e.store.Transition(ctx, op, RuntimeStatusSubmitted, receipt.ExternalRef, "", "")
	case RuntimeStatusSubmitted, RuntimeStatusRunning:
		observed, err := e.runtime.ObserveApply(ctx, op.ExternalRef, op.Topology, op.OperationKey)
		if err != nil {
			return err
		}
		if observed.ExternalRef != op.ExternalRef || observed.Topology != op.Topology || observed.OperationKey != op.OperationKey {
			return errors.New("apply observation identity mismatch")
		}
		switch observed.State {
		case OperationStateSucceeded:
			return e.store.Transition(ctx, op, RuntimeStatusSucceeded, op.ExternalRef, "", "")
		case OperationStateFailed, OperationStateCancelled:
			return e.store.Transition(ctx, op, RuntimeStatusApplyFailed, op.ExternalRef, runtimeFailureCode(observed), runtimeErrorClass(observed))
		case OperationStateSubmitted, OperationStateRunning:
			if observed.InputsRequired {
				return e.store.Transition(ctx, op, RuntimeStatusResupply, op.ExternalRef, "", "")
			}
			if observed.State == OperationStateSubmitted {
				return e.store.RecordRetry(ctx, op, "provider_pending")
			}
			return e.store.Transition(ctx, op, RuntimeStatusRunning, op.ExternalRef, "", "")
		default:
			return errors.New("unknown apply observation")
		}
	default:
		return errors.New("invalid apply operation phase")
	}
}

func ValidApplyTransition(from, to RuntimeOperationStatus) bool {
	switch from {
	case RuntimeStatusPending, RuntimeStatusResupply:
		return to == RuntimeStatusSubmitted || to == RuntimeStatusBlocked
	case RuntimeStatusSubmitted, RuntimeStatusRunning:
		return to == RuntimeStatusRunning || to == RuntimeStatusResupply || to == RuntimeStatusSucceeded || to == RuntimeStatusApplyFailed
	}
	return false
}

package reconcile

import (
	"context"
	"time"
)

// ReleaseAbsenceObserver verifies a successful, identity-bound catalog response.
// A missing HTTP resource or an ordinary nil topology observation is not proof.
// Implementations return an error when evidence is unavailable or contradictory.
type ReleaseAbsenceObserver interface {
	ObserveReleaseAbsence(context.Context, string) (bool, error)
}

// DestroyRequest is the complete identity of one destructive request. The
// operation key is supplied by the caller and must remain stable when a
// response is lost; callers must not generate a new key as a retry.
type DestroyRequest struct {
	Topology     string
	OperationKey string
	UnsafeState  bool
}

// OperationReceipt is the opaque reference returned after the runtime accepts a
// request. An empty reference is never a successful receipt.
type OperationReceipt struct {
	ExternalRef string
}

type OperationState string

const (
	OperationStateUnknown   OperationState = "unknown"
	OperationStateSubmitted OperationState = "submitted"
	OperationStateRunning   OperationState = "running"
	OperationStateSucceeded OperationState = "succeeded"
	OperationStateFailed    OperationState = "failed"
	OperationStateCancelled OperationState = "cancelled"
)

// OperationObservation is one bounded read of an accepted operation. The
// observer is given the expected topology and operation key and must reject a
// receipt belonging to another operation. Unknown provider states remain
// unknown and therefore cannot authorize cleanup.
type OperationObservation struct {
	ExternalRef    string
	Topology       string
	OperationKey   string
	State          OperationState
	InputsRequired bool
	ErrorCode      string
	ErrorClass     string
	Error          string
}

// DestroyRuntime separates one request/one observation from a blocking wait
// loop. Each method performs at most one external HTTP operation and obeys the
// context supplied by its caller. ObserveOperation verifies the returned
// operation identity against its expected topology and key.
type DestroyRuntime interface {
	SubmitDestroy(context.Context, DestroyRequest) (OperationReceipt, error)
	ObserveOperation(context.Context, string, string, string) (OperationObservation, error)
}

// CleanupRuntime contains the two post-operation reads/writes needed to
// release a workspace. Inspection is a fact; DeleteMetadata is allowed only
// after the caller has independently confirmed operation completion and an
// empty inventory.
type CleanupRuntime interface {
	InspectResources(context.Context, string) ([]RuntimeResource, error)
	DeleteMetadata(context.Context, string) error
}

// RuntimeResource is the provider-neutral identity needed to decide whether
// cleanup is safe. It intentionally lives in the reconcile port so app code
// does not depend on another app package's adapter-facing DTO.
type RuntimeResource struct {
	Resource   string
	Name       string
	Type       string
	Provider   string
	ExternalID string
	Status     string
}

// ApplyRequest preserves the payload of one immutable provider run. Inputs are
// re-derived in memory, never persisted in the operation journal.
type ApplyRequest struct {
	Topology, OperationKey, Revision string
	Deadline                         time.Time
	Inputs                           map[string]string
}
type ApplyRuntime interface {
	SubmitApply(context.Context, ApplyRequest) (OperationReceipt, error)
	ObserveApply(context.Context, string, string, string) (OperationObservation, error)
}

// Runtime error classes are the behavior contract. See docs/concepts/boundaries.md.
const (
	ErrorClassRetryable     = "retryable"
	ErrorClassTerminal      = "terminal"
	ErrorClassUnknown       = "unknown"
	ErrorClassNeedsOperator = "needs_operator"
)

// errorClassByCode mirrors the runtime contract for workers that predate the
// error_class field. Diagnosis only; it never authorizes a retry or release.
var errorClassByCode = map[string]string{
	"action_uncertain":              ErrorClassUnknown,
	"observation_unknown":           ErrorClassUnknown,
	"deadline_exceeded":             ErrorClassUnknown,
	"convergence_deadline_exceeded": ErrorClassUnknown,
	"lease_expired":                 ErrorClassUnknown,
	"state_missing":                 ErrorClassNeedsOperator,
	"state_conflict":                ErrorClassNeedsOperator,
	"plan_stale":                    ErrorClassNeedsOperator,
	"unsupported":                   ErrorClassTerminal,
	"cancelled":                     ErrorClassTerminal,
	"operation_failed":              ErrorClassTerminal,
}

// runtimeFailureCode keeps the runtime's diagnostic code as a bounded opaque
// value. A code this controller does not know is still a failure of unknown
// outcome; it is never mapped to success or to evidence of absence.
func runtimeFailureCode(observed OperationObservation) string {
	if validDiagnosticCode(observed.ErrorCode) {
		return observed.ErrorCode
	}
	return "operation_failed"
}

// runtimeErrorClass prefers the class the runtime declared. Without one, it
// falls back to the contract table so a worker that predates the field is
// classified the same way.
func runtimeErrorClass(observed OperationObservation) string {
	if validErrorClass(observed.ErrorClass) {
		return observed.ErrorClass
	}
	if class, ok := errorClassByCode[observed.ErrorCode]; ok {
		return class
	}
	if observed.ErrorCode == "" {
		return ""
	}
	return ErrorClassUnknown
}

func validErrorClass(class string) bool {
	switch class {
	case ErrorClassRetryable, ErrorClassTerminal, ErrorClassUnknown, ErrorClassNeedsOperator:
		return true
	}
	return false
}

func validDiagnosticCode(code string) bool {
	if len(code) == 0 || len(code) > 64 {
		return false
	}
	for _, c := range code {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

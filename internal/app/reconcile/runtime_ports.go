package reconcile

import "context"

// DestroyRequest is the complete identity of one destructive request. The
// operation key is supplied by the caller and must remain stable when a
// response is lost; callers must not generate a new key as a retry.
type DestroyRequest struct {
	Topology     string
	OperationKey string
	UnsafeState  bool
}

// OperationReceipt is the opaque reference returned after Sysbox accepts a
// request. An empty reference is never a successful modern receipt.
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
	ExternalRef  string
	Topology     string
	OperationKey string
	State        OperationState
	ErrorCode    string
	Error        string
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

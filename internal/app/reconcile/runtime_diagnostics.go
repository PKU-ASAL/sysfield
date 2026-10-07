package reconcile

import "context"

// RuntimeDiagnostic is a bounded aggregate of unresolved journal ownership.
// It deliberately contains no resource identity, provider text or Apply input.
// ErrorOperations means a recorded last_error, which may be a pending/retry
// diagnostic rather than a terminal failure. BackoffOperations counts operations
// waiting for a retry deadline, not retry attempts or state transitions.
type RuntimeDiagnostic struct {
	Intent            string
	Status            string
	Operations        int64
	OldestAgeSeconds  float64
	ErrorOperations   int64
	BackoffOperations int64
}

type RuntimeDiagnosticsReader interface {
	RuntimeDiagnostics(context.Context) ([]RuntimeDiagnostic, error)
}

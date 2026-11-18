package reconcile

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A bounded diagnostic code survives as-is, including codes this controller
// never hard-coded; an invalid value never reaches the journal.
func TestRuntimeFailureKeepsABoundedDiagnosticCode(t *testing.T) {
	for _, tc := range []struct{ code, want string }{
		{"lease_expired", "lease_expired"},
		{"observation_unknown", "observation_unknown"},
		{"state_missing", "state_missing"},
		{"action_uncertain", "action_uncertain"},
		{"convergence_deadline_exceeded", "convergence_deadline_exceeded"},
		{"future_code", "future_code"},
		{"", "operation_failed"},
		{"credentials=private", "operation_failed"},
		{strings.Repeat("a", 65), "operation_failed"},
	} {
		got := runtimeFailureCode(OperationObservation{ErrorCode: tc.code, Error: "private diagnostic"})
		require.Equal(t, tc.want, got, "code %q", tc.code)
	}
}

// The class is the behavior contract: prefer the one the runtime declared, fall
// back to the contract table for workers that predate the field, and keep an
// unknown code unknown.
func TestRuntimeErrorClassPrefersTheDeclaredClassThenTheContractTable(t *testing.T) {
	require.Equal(t, ErrorClassUnknown, runtimeErrorClass(OperationObservation{ErrorCode: "convergence_deadline_exceeded"}))
	require.Equal(t, ErrorClassUnknown, runtimeErrorClass(OperationObservation{ErrorCode: "future_code"}))
	require.Equal(t, ErrorClassTerminal, runtimeErrorClass(OperationObservation{ErrorCode: "future_code", ErrorClass: ErrorClassTerminal}))
	require.Equal(t, ErrorClassNeedsOperator, runtimeErrorClass(OperationObservation{ErrorCode: "state_missing"}))
	require.Equal(t, ErrorClassNeedsOperator, runtimeErrorClass(OperationObservation{ErrorCode: "state_missing", ErrorClass: "bogus"}), "an invalid class falls back to the table")
	require.Empty(t, runtimeErrorClass(OperationObservation{}))
}

// The mirrored table covers exactly the runtime's declared vocabulary.
func TestErrorClassTableCoversTheRuntimeContract(t *testing.T) {
	for _, code := range []string{
		"action_uncertain", "observation_unknown", "deadline_exceeded",
		"convergence_deadline_exceeded", "lease_expired", "state_missing",
		"state_conflict", "plan_stale", "unsupported", "cancelled", "operation_failed",
	} {
		require.Contains(t, errorClassByCode, code)
	}
	require.Len(t, errorClassByCode, 11)
}

// A failure that could not verify identity or state needs an operator; more
// retries of the same intent would guess at it.
func TestNeedsOperatorClassEscalatesDiagnosis(t *testing.T) {
	op := RuntimeOperation{Status: RuntimeStatusFailed, ErrorClass: ErrorClassNeedsOperator}
	require.Equal(t, RuntimeNeedsRecovery, DiagnoseRuntimeOperation(op))
	failed := RuntimeOperation{Status: RuntimeStatusFailed, ErrorClass: ErrorClassUnknown}
	require.Equal(t, RuntimeRetryingCleanup, DiagnoseRuntimeOperation(failed))
}

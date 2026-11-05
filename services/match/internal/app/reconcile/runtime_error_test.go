package reconcile

import "testing"

func TestRuntimeFailureCodeDoesNotInferReleaseOrPersistErrorText(t *testing.T) {
	for _, tc := range []struct{ code, want string }{
		{"lease_expired", "lease_expired"}, {"observation_unknown", "observation_unknown"}, {"state_missing", "state_missing"}, {"action_uncertain", "action_uncertain"}, {"", "operation_failed"}, {"future_code", "operation_failed"}, {"credentials=private", "operation_failed"},
	} {
		if got := runtimeFailureCode(OperationObservation{ErrorCode: tc.code, Error: "private diagnostic"}); got != tc.want {
			t.Fatalf("code %q got %q", tc.code, got)
		}
	}
}

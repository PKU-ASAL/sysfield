package reconcile

import "testing"

func TestRuntimeDiagnosisSeparatesWaitingFromNeedingAnOperator(t *testing.T) {
	for _, tc := range []struct {
		name string
		op   RuntimeOperation
		want RuntimeDiagnosis
	}{
		{"finished release", RuntimeOperation{Intent: RuntimeIntentSuspend, Status: RuntimeStatusSucceeded, ExternalRef: "op-1"}, RuntimeSettled},
		{"finished apply", RuntimeOperation{Intent: RuntimeIntentApply, Status: RuntimeStatusSucceeded, ExternalRef: "run-1"}, RuntimeSettled},
		{"handed to cleanup", RuntimeOperation{Intent: RuntimeIntentApply, Status: RuntimeStatusHandedOff, ExternalRef: "run-1"}, RuntimeSettled},
		{"apply running", RuntimeOperation{Intent: RuntimeIntentApply, Status: RuntimeStatusRunning, ExternalRef: "run-1"}, RuntimeInProgress},
		{"release submitted", RuntimeOperation{Intent: RuntimeIntentSuspend, Status: RuntimeStatusSubmitted, ExternalRef: "op-1"}, RuntimeInProgress},
		{"release confirming", RuntimeOperation{Intent: RuntimeIntentArchive, Status: RuntimeStatusDestroyed, ExternalRef: "op-1"}, RuntimeInProgress},
		{"not sent yet", RuntimeOperation{Intent: RuntimeIntentApply, Status: RuntimeStatusPending}, RuntimeInProgress},
		{"no worker available", RuntimeOperation{Intent: RuntimeIntentApply, Status: RuntimeStatusPending, LastError: "placement_unavailable"}, RuntimeWaitingForWorker},
		// The run failed on its worker: the controller will not retry and nothing
		// else will move it. Someone has to look at that worker.
		{"release failed on the worker", RuntimeOperation{Intent: RuntimeIntentSuspend, Status: RuntimeStatusFailed, ExternalRef: "op-1", LastError: "lease_expired"}, RuntimeNeedsRecovery},
		{"conflicting apply", RuntimeOperation{Intent: RuntimeIntentApply, Status: RuntimeStatusBlocked, LastError: "apply_payload_conflict"}, RuntimeNeedsRecovery},
		// A failed apply keeps its topology until a reset or archive takes it over.
		{"apply failed", RuntimeOperation{Intent: RuntimeIntentApply, Status: RuntimeStatusApplyFailed, ExternalRef: "run-1", LastError: "lease_expired"}, RuntimeAwaitingCleanup},
		// Only an authoritative absence on its worker can still close this one.
		{"release failed before any run", RuntimeOperation{Intent: RuntimeIntentSuspend, Status: RuntimeStatusFailed}, RuntimeNeedsRecovery},
	} {
		if got := DiagnoseRuntimeOperation(tc.op); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

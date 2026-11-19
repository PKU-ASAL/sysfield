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
		{"worker refused admission", RuntimeOperation{Intent: RuntimeIntentApply, Status: RuntimeStatusPending, LastError: "worker_admission_refused"}, RuntimeWaitingForWorker},
		// A release that failed on its worker is checked and submitted again.
		{"release failed on the worker", RuntimeOperation{Intent: RuntimeIntentSuspend, Status: RuntimeStatusFailed, ExternalRef: "op-1", LastError: "lease_expired"}, RuntimeRetryingCleanup},
		{"release failed before any run", RuntimeOperation{Intent: RuntimeIntentSuspend, Status: RuntimeStatusFailed}, RuntimeRetryingCleanup},
		{"second attempt waiting", RuntimeOperation{Intent: RuntimeIntentRebuild, Status: RuntimeStatusPending, Retry: 1}, RuntimeRetryingCleanup},
		{"second attempt running", RuntimeOperation{Intent: RuntimeIntentRebuild, Status: RuntimeStatusRunning, ExternalRef: "op-2", Retry: 1}, RuntimeRetryingCleanup},
		{"second attempt finished", RuntimeOperation{Intent: RuntimeIntentRebuild, Status: RuntimeStatusSucceeded, ExternalRef: "op-2", Retry: 1}, RuntimeSettled},
		// The controller never gives up, but a release that keeps failing will
		// not fix itself: someone has to look at that worker.
		{"release keeps failing", RuntimeOperation{Intent: RuntimeIntentRebuild, Status: RuntimeStatusFailed, ExternalRef: "op-6", Retry: ReleaseRetryAttention}, RuntimeNeedsRecovery},
		{"another attempt after many", RuntimeOperation{Intent: RuntimeIntentRebuild, Status: RuntimeStatusPending, Retry: ReleaseRetryAttention + 1}, RuntimeNeedsRecovery},
		// An apply that failed, or that its worker refused, keeps its topology
		// until a rebuild, reset or archive takes it over.
		{"apply failed", RuntimeOperation{Intent: RuntimeIntentApply, Status: RuntimeStatusApplyFailed, ExternalRef: "run-1", LastError: "lease_expired"}, RuntimeAwaitingCleanup},
		{"conflicting apply", RuntimeOperation{Intent: RuntimeIntentApply, Status: RuntimeStatusBlocked, LastError: "apply_payload_conflict"}, RuntimeAwaitingCleanup},
	} {
		if got := DiagnoseRuntimeOperation(tc.op); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

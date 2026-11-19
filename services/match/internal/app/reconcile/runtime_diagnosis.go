package reconcile

// RuntimeDiagnosis says, for an operator, what a journal row is waiting for.
// It only reads the row: it never changes what the controller does next.
type RuntimeDiagnosis string

const (
	// RuntimeSettled: the operation finished, or a newer intent took it over.
	RuntimeSettled RuntimeDiagnosis = "settled"
	// RuntimeInProgress: the controller is still working on it.
	RuntimeInProgress RuntimeDiagnosis = "in_progress"
	// RuntimeWaitingForWorker: nothing was sent because no worker may take the
	// environment now (no eligible worker, or the chosen one refused admission);
	// it is retried.
	RuntimeWaitingForWorker RuntimeDiagnosis = "waiting_for_worker"
	// RuntimeAwaitingCleanup: the apply failed on its worker, or the worker
	// refused it, and it keeps its topology until a rebuild, reset or archive
	// hands it to cleanup.
	RuntimeAwaitingCleanup RuntimeDiagnosis = "awaiting_cleanup"
	// RuntimeRetryingCleanup: a release failed on its worker. The controller
	// checks whether the topology was released there and otherwise submits
	// the release again, with a growing delay.
	RuntimeRetryingCleanup RuntimeDiagnosis = "retrying_cleanup"
	// RuntimeNeedsRecovery: the release has failed ReleaseRetryAttention times
	// or more. The controller keeps trying, but the topology has to be
	// inspected on the worker that holds it.
	RuntimeNeedsRecovery RuntimeDiagnosis = "needs_recovery"
)

// ReleaseRetryAttention is the number of failed attempts after which a
// release is reported as needing an operator. It does not stop the retries.
const ReleaseRetryAttention = 5

// DiagnoseRuntimeOperation classifies one journal row.
func DiagnoseRuntimeOperation(op RuntimeOperation) RuntimeDiagnosis {
	switch op.Status {
	case RuntimeStatusSucceeded, RuntimeStatusHandedOff:
		return RuntimeSettled
	case RuntimeStatusApplyFailed, RuntimeStatusBlocked:
		return RuntimeAwaitingCleanup
	}
	if op.Status == RuntimeStatusFailed && op.ErrorClass == ErrorClassNeedsOperator {
		// The runtime could not verify identity or state; more retries of the
		// same intent would guess. Report it before the retry threshold.
		return RuntimeNeedsRecovery
	}
	if op.Retry >= ReleaseRetryAttention {
		return RuntimeNeedsRecovery
	}
	if op.Status == RuntimeStatusFailed || op.Retry > 0 {
		return RuntimeRetryingCleanup
	}
	if op.LastError == "placement_unavailable" || op.LastError == "worker_admission_refused" {
		return RuntimeWaitingForWorker
	}
	return RuntimeInProgress
}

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
	// environment now; it is retried.
	RuntimeWaitingForWorker RuntimeDiagnosis = "waiting_for_worker"
	// RuntimeAwaitingCleanup: the apply failed on its worker and keeps its
	// topology until a reset or archive hands it to cleanup.
	RuntimeAwaitingCleanup RuntimeDiagnosis = "awaiting_cleanup"
	// RuntimeNeedsRecovery: the controller will not move this row again. Its
	// topology has to be inspected on the worker that holds it.
	RuntimeNeedsRecovery RuntimeDiagnosis = "needs_recovery"
)

// DiagnoseRuntimeOperation classifies one journal row.
func DiagnoseRuntimeOperation(op RuntimeOperation) RuntimeDiagnosis {
	switch op.Status {
	case RuntimeStatusSucceeded, RuntimeStatusHandedOff:
		return RuntimeSettled
	case RuntimeStatusFailed, RuntimeStatusBlocked:
		// A failed release keeps ownership of its topology and has no further
		// transition; a blocked apply was refused as a conflicting payload.
		return RuntimeNeedsRecovery
	case RuntimeStatusApplyFailed:
		return RuntimeAwaitingCleanup
	}
	if op.LastError == "placement_unavailable" {
		return RuntimeWaitingForWorker
	}
	return RuntimeInProgress
}

package reconcile

import "fmt"

// ReleaseOperatorAttention is how many release attempts in a row must have ended with the runtime's
// needs_operator answer before the release of a generation counts as something retrying cannot fix.
const ReleaseOperatorAttention = 3

// ReleaseNeedsOperator reports whether the release of one generation has stopped being something the controller can
// fix by trying again, and says why in a line an administrator can read later.
//
// ops are the generation's operations, oldest first. The release is stuck when its newest finished attempts, at
// least ReleaseOperatorAttention of them in a row, all ended needs_operator: the runtime refused to guess, so
// another identical attempt can only get the same answer. An attempt still in flight is the next retry and is not
// counted. Any other answer in the run (retryable, unknown, terminal) breaks it, and a release that succeeded is not
// stuck at all. This only reports; it never marks anything released.
func ReleaseNeedsOperator(ops []RuntimeOperation) (summary string, stuck bool) {
	run := 0
	var newest RuntimeOperation
	for i := len(ops) - 1; i >= 0; i-- {
		op := ops[i]
		if !isReleaseIntent(op.Intent) {
			continue
		}
		if op.Status == RuntimeStatusSucceeded {
			return "", false
		}
		if run == 0 && releaseAttemptInFlight(op) {
			continue
		}
		if op.ErrorClass != ErrorClassNeedsOperator {
			break
		}
		if run == 0 {
			newest = op
		}
		run++
	}
	if run < ReleaseOperatorAttention {
		return "", false
	}
	return fmt.Sprintf("release needs an operator: the last %d %s attempts all ended %s (%s) and none succeeded",
		run, newest.Intent, newest.ErrorClass, newest.LastError), true
}

// releaseAttemptInFlight is an attempt that has not produced an answer yet: it is the retry that follows the
// answers before it, so it neither extends nor breaks the run of them.
func releaseAttemptInFlight(op RuntimeOperation) bool {
	if op.ErrorClass != "" {
		return false
	}
	switch op.Status {
	case RuntimeStatusPending, RuntimeStatusSubmitted, RuntimeStatusRunning, RuntimeStatusResupply, RuntimeStatusDestroyed:
		return true
	default:
		return false
	}
}

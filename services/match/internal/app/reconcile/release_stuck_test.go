package reconcile

import (
	"strings"
	"testing"
)

func releaseOp(intent RuntimeOperationIntent, status RuntimeOperationStatus, class string) RuntimeOperation {
	op := RuntimeOperation{Intent: intent, Status: status, ErrorClass: class}
	if class != "" {
		op.LastError = "state_conflict"
	}
	return op
}

func TestReleaseNeedsOperatorOnlyAfterRepeatedOperatorAnswers(t *testing.T) {
	failed := func() RuntimeOperation {
		return releaseOp(RuntimeIntentSuspend, RuntimeStatusFailed, ErrorClassNeedsOperator)
	}
	superseded := func() RuntimeOperation {
		return releaseOp(RuntimeIntentSuspend, RuntimeStatusHandedOff, ErrorClassNeedsOperator)
	}
	for _, tc := range []struct {
		name string
		ops  []RuntimeOperation
		want bool
	}{
		{"no history", nil, false},
		{"first answer is not enough", []RuntimeOperation{failed()}, false},
		{"two answers are not enough", []RuntimeOperation{superseded(), failed()}, false},
		{"three in a row", []RuntimeOperation{superseded(), superseded(), failed()}, true},
		// The retry that is running right now is not an answer yet.
		{"newest attempt in flight", []RuntimeOperation{superseded(), superseded(), failed(),
			releaseOp(RuntimeIntentSuspend, RuntimeStatusRunning, "")}, true},
		{"newest attempt not sent yet", []RuntimeOperation{superseded(), superseded(), failed(),
			releaseOp(RuntimeIntentSuspend, RuntimeStatusPending, "")}, true},
		{"in flight does not make two enough", []RuntimeOperation{superseded(), failed(),
			releaseOp(RuntimeIntentSuspend, RuntimeStatusRunning, "")}, false},
		// A different answer means the situation changed: the run starts over.
		{"newest answer is retryable", []RuntimeOperation{superseded(), superseded(), failed(),
			releaseOp(RuntimeIntentSuspend, RuntimeStatusFailed, ErrorClassRetryable)}, false},
		{"newest answer is unknown", []RuntimeOperation{superseded(), superseded(), failed(),
			releaseOp(RuntimeIntentSuspend, RuntimeStatusFailed, ErrorClassUnknown)}, false},
		{"an older different answer does not matter", []RuntimeOperation{
			releaseOp(RuntimeIntentSuspend, RuntimeStatusFailed, ErrorClassUnknown), superseded(), superseded(), failed()}, true},
		// Unknown outcomes are observed and recovered, never given up on: lease_expired is not an operator answer.
		{"ten unknown answers", func() []RuntimeOperation {
			var ops []RuntimeOperation
			for i := 0; i < 10; i++ {
				ops = append(ops, releaseOp(RuntimeIntentSuspend, RuntimeStatusFailed, ErrorClassUnknown))
			}
			return ops
		}(), false},
		// A release that worked means there is nothing to acknowledge.
		{"released", []RuntimeOperation{superseded(), superseded(), failed(),
			releaseOp(RuntimeIntentSuspend, RuntimeStatusSucceeded, "")}, false},
		// Only releases count. An apply that never converged says nothing about cleanup.
		{"apply answers are not releases", []RuntimeOperation{
			releaseOp(RuntimeIntentApply, RuntimeStatusFailed, ErrorClassNeedsOperator),
			releaseOp(RuntimeIntentApply, RuntimeStatusFailed, ErrorClassNeedsOperator),
			releaseOp(RuntimeIntentApply, RuntimeStatusFailed, ErrorClassNeedsOperator)}, false},
		{"destroy counts", []RuntimeOperation{
			releaseOp(RuntimeIntentDestroy, RuntimeStatusHandedOff, ErrorClassNeedsOperator),
			releaseOp(RuntimeIntentDestroy, RuntimeStatusHandedOff, ErrorClassNeedsOperator),
			releaseOp(RuntimeIntentDestroy, RuntimeStatusFailed, ErrorClassNeedsOperator)}, true},
	} {
		summary, got := ReleaseNeedsOperator(tc.ops)
		if got != tc.want {
			t.Errorf("%s: stuck = %v, want %v", tc.name, got, tc.want)
		}
		if got && summary == "" {
			t.Errorf("%s: a stuck release must say why", tc.name)
		}
		if !got && summary != "" {
			t.Errorf("%s: nothing to report when not stuck, got %q", tc.name, summary)
		}
	}
}

func TestReleaseNeedsOperatorSummaryNamesTheEvidence(t *testing.T) {
	ops := []RuntimeOperation{
		releaseOp(RuntimeIntentSuspend, RuntimeStatusHandedOff, ErrorClassNeedsOperator),
		releaseOp(RuntimeIntentSuspend, RuntimeStatusHandedOff, ErrorClassNeedsOperator),
		releaseOp(RuntimeIntentSuspend, RuntimeStatusFailed, ErrorClassNeedsOperator),
	}
	summary, stuck := ReleaseNeedsOperator(ops)
	if !stuck {
		t.Fatal("three operator answers in a row are stuck")
	}
	for _, want := range []string{"suspend", "3", "state_conflict", "needs_operator"} {
		if !strings.Contains(summary, want) {
			t.Errorf("summary %q must mention %q", summary, want)
		}
	}
}

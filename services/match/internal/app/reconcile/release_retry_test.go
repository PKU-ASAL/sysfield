package reconcile

import (
	"context"
	"errors"
	"testing"
	"time"
)

// inspection answers cleanup-inspection: released means the worker holds a
// current cleanup receipt for an empty topology.
type inspection struct {
	released  bool
	inspected int
	deleted   int
}

func (c *inspection) InspectResources(context.Context, string) ([]RuntimeResource, error) {
	c.inspected++
	if c.released {
		return nil, nil
	}
	return nil, errors.New("cleanup lacks current recorded receipt")
}
func (c *inspection) DeleteMetadata(context.Context, string) error { c.deleted++; return nil }

func failedRelease(failedAt time.Time, retry int) RuntimeOperation {
	return RuntimeOperation{ID: "op", AssignmentID: "assign", Generation: 2, IntentRevision: 7, Intent: RuntimeIntentRebuild, Topology: "cf", OperationKey: ReleaseAttemptKey("assign", 2, RuntimeIntentRebuild, 7, retry), Status: RuntimeStatusFailed, ExternalRef: "run-1", LastError: "action_uncertain", Version: 4, Retry: retry, NextAttemptAt: failedAt}
}

// The production incident ended here: the reset's Destroy failed and nothing
// ever looked at the row again. A failed release is submitted again, as a new
// request, once its backoff has passed.
func TestFailedReleaseIsSubmittedAgainAfterItsBackoff(t *testing.T) {
	s := &memoryRuntimeOperationStore{op: failedRelease(time.Now().Add(-ReleaseRetryDelay(1)-time.Second), 0)}
	probe := &runtimeProbeRecovery{}
	c := &inspection{}
	e := NewRuntimeOperationExecutor(s, probe, c)
	if err := e.Step(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	if len(s.retried) != 1 || s.retried[0].ExternalRef != "run-1" {
		t.Fatalf("failed release was not handed to a new attempt: %+v", s.retried)
	}
	if len(probe.keys) != 0 {
		t.Fatal("handing over and submitting are separate steps")
	}
	if err := e.Step(context.Background(), "op-retry"); err != nil {
		t.Fatal(err)
	}
	if len(probe.keys) != 1 || probe.keys[0] == failedRelease(time.Time{}, 0).OperationKey {
		t.Fatalf("the retry must use a new key, the provider answers the old one with the failed run: %v", probe.keys)
	}
	if s.op.Status != RuntimeStatusSubmitted {
		t.Fatal(s.op)
	}
}

func TestFailedReleaseWaitsOutItsBackoff(t *testing.T) {
	s := &memoryRuntimeOperationStore{op: failedRelease(time.Now().Add(-time.Second), 0)}
	c := &inspection{}
	if err := NewRuntimeOperationExecutor(s, &runtimeProbeRecovery{}, c).Step(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	if len(s.retried) != 0 || s.op.Status != RuntimeStatusFailed {
		t.Fatalf("retried before the backoff passed: %+v", s.op)
	}
	if c.inspected != 1 {
		t.Fatal("a waiting release still checks whether its topology was released meanwhile")
	}
}

// An operator who destroys the topology on its worker leaves a current
// cleanup receipt. The controller picks that up without a new request and
// without anyone editing the journal.
func TestFailedReleaseCompletesOnceTheWorkerReportsTheTopologyReleased(t *testing.T) {
	s := &memoryRuntimeOperationStore{op: failedRelease(time.Now().Add(-time.Second), 3)}
	probe := &runtimeProbeRecovery{}
	c := &inspection{released: true}
	e := NewRuntimeOperationExecutor(s, probe, c)
	if err := e.Step(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	if s.op.Status != RuntimeStatusDeleting || s.op.ExternalRef != "run-1" {
		t.Fatalf("released topology not carried on to metadata deletion: %+v", s.op)
	}
	if err := e.Step(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	if s.op.Status != RuntimeStatusSucceeded || c.deleted != 1 || len(probe.keys) != 0 || len(s.retried) != 0 {
		t.Fatalf("op=%+v deleted=%d submitted=%v", s.op, c.deleted, probe.keys)
	}
}

func TestReleaseRetryDelayGrowsAndIsCapped(t *testing.T) {
	previous := time.Duration(0)
	for retry := 1; retry <= 6; retry++ {
		delay := ReleaseRetryDelay(retry)
		if delay <= previous {
			t.Fatalf("retry %d: %s does not grow past %s", retry, delay, previous)
		}
		previous = delay
	}
	if ReleaseRetryDelay(1) > time.Minute {
		t.Fatal("the first retry should not keep a contestant waiting for minutes")
	}
	if ReleaseRetryDelay(50) != ReleaseRetryDelay(500) || ReleaseRetryDelay(500) > 15*time.Minute {
		t.Fatal("the delay must settle at a bound")
	}
}

func TestReleaseAttemptKeyKeepsTheFirstAttemptsKey(t *testing.T) {
	first := ReleaseAttemptKey("assign", 2, RuntimeIntentSuspend, 7, 0)
	if first != RuntimeOperationKey("assign", 2, RuntimeIntentSuspend, 7) {
		t.Fatal("existing journal rows keep their key")
	}
	if second := ReleaseAttemptKey("assign", 2, RuntimeIntentSuspend, 7, 1); second == first || second == ReleaseAttemptKey("assign", 2, RuntimeIntentSuspend, 7, 2) {
		t.Fatal("each attempt needs its own key")
	}
}

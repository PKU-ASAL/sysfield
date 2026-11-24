package reconcile

import (
	"context"
	"errors"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/placement"
)

type applyMemoryStore struct{ memoryRuntimeOperationStore }

func (s *applyMemoryStore) EnsureApply(context.Context, string, int, string, int64, string, string, time.Time) (RuntimeOperation, error) {
	return s.op, nil
}

type applyProbe struct {
	requests     []ApplyRequest
	unknown      bool
	observations int
	hydration    bool
}

func (p *applyProbe) SubmitApply(_ context.Context, r ApplyRequest) (OperationReceipt, error) {
	p.requests = append(p.requests, r)
	if p.unknown {
		return OperationReceipt{}, errors.New("unknown")
	}
	return OperationReceipt{ExternalRef: "run"}, nil
}
func (p *applyProbe) ObserveApply(_ context.Context, ref, topology, key string) (OperationObservation, error) {
	p.observations++
	return OperationObservation{ExternalRef: ref, Topology: topology, OperationKey: key, State: func() OperationState {
		if p.hydration {
			return OperationStateRunning
		}
		return OperationStateSucceeded
	}(), InputsRequired: p.hydration}, nil
}
func TestApplyUnknownSubmissionRetainsImmutablePayload(t *testing.T) {
	inputs := map[string]string{"flag": "sensitive"}
	deadline := time.Now().UTC().Add(time.Hour)
	s := &applyMemoryStore{memoryRuntimeOperationStore{op: RuntimeOperation{ID: "op", Intent: RuntimeIntentApply, Status: RuntimeStatusPending, OperationKey: "apply:a:0:1", Topology: "cf-a", Revision: "rev", InputDigest: ApplyInputDigest(inputs), Deadline: deadline}}}
	p := &applyProbe{unknown: true}
	e := NewApplyOperationExecutor(s, p, func(context.Context, RuntimeOperation) (map[string]string, error) { return inputs, nil })
	for range 2 {
		if e.Step(context.Background(), "op") == nil {
			t.Fatal("expected unknown")
		}
	}
	if len(p.requests) != 2 || p.requests[0].OperationKey != p.requests[1].OperationKey || !p.requests[0].Deadline.Equal(deadline) {
		t.Fatal(p.requests)
	}
	p.unknown = false
	if err := e.Step(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	if p.observations != 0 {
		t.Fatal("submit step must not observe")
	}
	if err := e.Step(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	if s.op.Status != RuntimeStatusSucceeded {
		t.Fatal(s.op)
	}
	if err := e.Step(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	if len(p.requests) != 3 || p.observations != 1 {
		t.Fatal("terminal apply replayed")
	}
}
func TestApplyRejectsChangedInputsBeforeSending(t *testing.T) {
	s := &applyMemoryStore{memoryRuntimeOperationStore{op: RuntimeOperation{Intent: RuntimeIntentApply, Status: RuntimeStatusPending, InputDigest: ApplyInputDigest(map[string]string{"flag": "original"})}}}
	p := &applyProbe{}
	e := NewApplyOperationExecutor(s, p, func(context.Context, RuntimeOperation) (map[string]string, error) {
		return map[string]string{"flag": "changed"}, nil
	})
	if e.Step(context.Background(), "op") == nil {
		t.Fatal("accepted changed inputs")
	}
	if len(p.requests) != 0 {
		t.Fatal("sent mismatched inputs")
	}
}

func (s *applyMemoryStore) FindByOperationKey(context.Context, string) (*RuntimeOperation, error) {
	return &s.op, nil
}
func (s *applyMemoryStore) HandoffFailedApply(context.Context, RuntimeOperation, RuntimeOperationIntent, int64) (RuntimeOperation, error) {
	return s.op, nil
}

func TestApplyRehydratesRestartWithoutNewReceipt(t *testing.T) {
	inputs := map[string]string{"flag": "secret"}
	s := &applyMemoryStore{memoryRuntimeOperationStore{op: RuntimeOperation{ID: "op", Intent: RuntimeIntentApply, Status: RuntimeStatusSubmitted, ExternalRef: "run", OperationKey: "apply:a:0:1", Topology: "cf-a", InputDigest: ApplyInputDigest(inputs)}}}
	p := &applyProbe{hydration: true}
	e := NewApplyOperationExecutor(s, p, func(context.Context, RuntimeOperation) (map[string]string, error) { return inputs, nil })
	if err := e.Step(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	if s.op.Status != RuntimeStatusResupply || s.op.ExternalRef != "run" || len(p.requests) != 0 {
		t.Fatal(s.op)
	}
	if err := e.Step(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	if len(p.requests) != 1 || p.requests[0].OperationKey != "apply:a:0:1" || s.op.ExternalRef != "run" {
		t.Fatal(s.op, p.requests)
	}
}

// A worker's admission refusal leaves the apply pending: nothing ran there,
// so the same key is submitted again once the worker can take it. Treating it
// as a payload conflict would send the assignment to rebuild with no real
// defect to fix.
func TestApplyAdmissionRefusalRetriesTheSameRequest(t *testing.T) {
	inputs := map[string]string{"flag": "sensitive"}
	s := &retryCodes{applyMemoryStore: applyMemoryStore{memoryRuntimeOperationStore{op: pendingApply(inputs)}}}
	runtime := &refusingApply{}
	e := NewApplyOperationExecutor(s, runtime, func(context.Context, RuntimeOperation) (map[string]string, error) { return inputs, nil })
	if err := e.Step(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	if s.op.Status != RuntimeStatusPending || len(runtime.requests) != 1 {
		t.Fatalf("status %s, requests %d", s.op.Status, len(runtime.requests))
	}
	if len(s.codes) != 1 || s.codes[0] != "worker_admission_refused" {
		t.Fatalf("retry codes %v", s.codes)
	}
}

type refusingApply struct{ requests []ApplyRequest }

func (p *refusingApply) SubmitApply(_ context.Context, r ApplyRequest) (OperationReceipt, error) {
	p.requests = append(p.requests, r)
	return OperationReceipt{}, ErrApplyAdmissionRefused
}
func (p *refusingApply) ObserveApply(context.Context, string, string, string) (OperationObservation, error) {
	return OperationObservation{}, errors.New("refused apply must not be observed")
}

type conflictingApply struct{ applyProbe }

func (p *conflictingApply) SubmitApply(context.Context, ApplyRequest) (OperationReceipt, error) {
	return OperationReceipt{}, ErrApplyPayloadConflict
}
func TestApplyConflictBlocksWithoutInventingTerminalFailure(t *testing.T) {
	s := &applyMemoryStore{memoryRuntimeOperationStore{op: RuntimeOperation{Intent: RuntimeIntentApply, Status: RuntimeStatusPending, InputDigest: ApplyInputDigest(nil)}}}
	e := NewApplyOperationExecutor(s, &conflictingApply{}, func(context.Context, RuntimeOperation) (map[string]string, error) { return nil, nil })
	if err := e.Step(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	if s.op.Status != RuntimeStatusBlocked || s.op.ExternalRef != "" {
		t.Fatal(s.op)
	}
	if err := e.Step(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
}

type placementProbe struct {
	calls [][2]string
	err   error
}

func (p *placementProbe) Place(_ context.Context, assignmentID, topology, _ string, _ map[string]string) (string, error) {
	p.calls = append(p.calls, [2]string{assignmentID, topology})
	return "worker-a", p.err
}

type retryCodes struct {
	applyMemoryStore
	codes []string
}

func (s *retryCodes) RecordRetry(_ context.Context, _ RuntimeOperation, code string) error {
	s.codes = append(s.codes, code)
	return nil
}

func pendingApply(inputs map[string]string) RuntimeOperation {
	return RuntimeOperation{ID: "op", AssignmentID: "assign-1", Intent: RuntimeIntentApply, Status: RuntimeStatusPending,
		OperationKey: "apply:assign-1:0:1", Topology: "cf-a", Revision: "rev", InputDigest: ApplyInputDigest(inputs), Deadline: time.Now().Add(time.Hour)}
}

// A lost response is retried on the same worker, so the worker must be on
// record before the first request can reach any host.
func TestApplyFixesItsWorkerBeforeEverySubmission(t *testing.T) {
	inputs := map[string]string{"flag": "sensitive"}
	s := &applyMemoryStore{memoryRuntimeOperationStore{op: pendingApply(inputs)}}
	runtime, placer := &applyProbe{unknown: true}, &placementProbe{}
	e := NewApplyOperationExecutor(s, runtime, func(context.Context, RuntimeOperation) (map[string]string, error) { return inputs, nil }).WithPlacement(placer)
	for range 2 {
		if e.Step(context.Background(), "op") == nil {
			t.Fatal("expected unknown submission")
		}
	}
	if len(placer.calls) != 2 || placer.calls[0] != [2]string{"assign-1", "cf-a"} || len(runtime.requests) != 2 {
		t.Fatalf("placements %v, requests %d", placer.calls, len(runtime.requests))
	}
}

func TestApplyWithoutAnEligibleWorkerSendsNothingAndSaysWhy(t *testing.T) {
	inputs := map[string]string{"flag": "sensitive"}
	s := &retryCodes{applyMemoryStore: applyMemoryStore{memoryRuntimeOperationStore{op: pendingApply(inputs)}}}
	runtime, placer := &applyProbe{}, &placementProbe{err: placement.ErrNoEligibleWorker}
	e := NewApplyOperationExecutor(s, runtime, func(context.Context, RuntimeOperation) (map[string]string, error) { return inputs, nil }).WithPlacement(placer)
	if err := e.Step(context.Background(), "op"); !errors.Is(err, placement.ErrNoEligibleWorker) {
		t.Fatalf("got %v", err)
	}
	if len(runtime.requests) != 0 || s.op.Status != RuntimeStatusPending {
		t.Fatalf("requests %d, status %s", len(runtime.requests), s.op.Status)
	}
	if len(s.codes) != 1 || s.codes[0] != "placement_unavailable" {
		t.Fatalf("retry codes %v", s.codes)
	}
}

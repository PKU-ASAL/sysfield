package reconcile

import (
	"context"
	"errors"
	"testing"
	"time"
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

package reconcile

import (
	"context"
	"errors"
	"testing"
)

func TestRuntimeOperationKeyIsStableAndIntentScoped(t *testing.T) {
	got := RuntimeOperationKey("assignment-1", 3, RuntimeIntentDestroy)
	if got != "destroy:assignment-1:3" {
		t.Fatalf("key = %q", got)
	}
	if got == RuntimeOperationKey("assignment-1", 3, RuntimeIntentSuspend) {
		t.Fatal("different intents must not share an operation key")
	}
}

func TestOperationExecutorReusesKeyAfterUnknownSubmit(t *testing.T) {
	store := &memoryRuntimeOperationStore{op: RuntimeOperation{ID: "op-1", AssignmentID: "a", Generation: 2, Intent: RuntimeIntentDestroy, Topology: "cf-a-2", OperationKey: "destroy:a:2"}}
	runtime := &unknownSubmitRuntime{}
	e := NewRuntimeOperationExecutor(store, runtime, nil)
	if err := e.Step(context.Background(), "op-1"); err == nil {
		t.Fatal("first unknown submit must remain pending")
	}
	if err := e.Step(context.Background(), "op-1"); err == nil {
		t.Fatal("retry should still use the same stable key")
	}
	if len(runtime.requests) != 2 || runtime.requests[0].OperationKey != runtime.requests[1].OperationKey {
		t.Fatalf("requests = %#v", runtime.requests)
	}
}

func TestOperationExecutorDoesNotCleanupUnknownObservation(t *testing.T) {
	store := &memoryRuntimeOperationStore{op: RuntimeOperation{ID: "op-1", AssignmentID: "a", Generation: 2, Intent: RuntimeIntentDestroy, Topology: "cf-a-2", OperationKey: "destroy:a:2", ExternalRef: "run-1", Status: RuntimeStatusSubmitted}}
	runtime := &unknownObservationRuntime{}
	cleanup := &cleanupProbe{}
	e := NewRuntimeOperationExecutor(store, runtime, cleanup)
	if err := e.Step(context.Background(), "op-1"); err == nil {
		t.Fatal("unknown observation must be reported")
	}
	if cleanup.deleted {
		t.Fatal("unknown observation must never delete metadata")
	}
}

type memoryRuntimeOperationStore struct{ op RuntimeOperation }

func (s *memoryRuntimeOperationStore) Ensure(_ context.Context, assignment string, generation int, intent RuntimeOperationIntent, topology string) (RuntimeOperation, error) {
	if s.op.ID == "" {
		s.op = RuntimeOperation{ID: "op-1", AssignmentID: assignment, Generation: generation, Intent: intent, Topology: topology, OperationKey: RuntimeOperationKey(assignment, generation, intent), Status: RuntimeStatusPending}
	}
	return s.op, nil
}

func (s *memoryRuntimeOperationStore) Load(_ context.Context, id string) (RuntimeOperation, error) {
	if s.op.ID != id {
		return RuntimeOperation{}, errors.New("missing")
	}
	return s.op, nil
}
func (s *memoryRuntimeOperationStore) Submitted(_ context.Context, id, ref string) error {
	s.op.ID = id
	s.op.ExternalRef = ref
	s.op.Status = RuntimeStatusSubmitted
	return nil
}
func (s *memoryRuntimeOperationStore) Observed(_ context.Context, id string, status RuntimeOperationStatus, message string) error {
	s.op.ID = id
	s.op.Status = status
	s.op.LastError = message
	return nil
}
func (s *memoryRuntimeOperationStore) Retry(_ context.Context, id, message string) error {
	s.op.ID = id
	s.op.LastError = message
	return nil
}

type unknownSubmitRuntime struct{ requests []DestroyRequest }

func (r *unknownSubmitRuntime) SubmitDestroy(_ context.Context, req DestroyRequest) (OperationReceipt, error) {
	r.requests = append(r.requests, req)
	return OperationReceipt{}, errors.New("connection reset")
}
func (r *unknownSubmitRuntime) ObserveOperation(context.Context, string, string, string) (OperationObservation, error) {
	return OperationObservation{}, errors.New("unused")
}

type unknownObservationRuntime struct{}

func (r *unknownObservationRuntime) SubmitDestroy(context.Context, DestroyRequest) (OperationReceipt, error) {
	return OperationReceipt{ExternalRef: "run-1"}, nil
}
func (r *unknownObservationRuntime) ObserveOperation(context.Context, string, string, string) (OperationObservation, error) {
	return OperationObservation{}, errors.New("provider unavailable")
}

type cleanupProbe struct{ deleted bool }

func (c *cleanupProbe) InspectResources(context.Context, string) ([]RuntimeResource, error) {
	return nil, nil
}
func (c *cleanupProbe) DeleteMetadata(context.Context, string) error { c.deleted = true; return nil }

package reconcile

import (
	"context"
	"errors"
	"testing"
	"time"
)

type memoryRuntimeOperationStore struct {
	op      RuntimeOperation
	fail    bool
	retried []RuntimeOperation
}

func (s *memoryRuntimeOperationStore) RetryFailedRelease(_ context.Context, failed RuntimeOperation) (RuntimeOperation, error) {
	if failed.Version != s.op.Version || s.op.Status != RuntimeStatusFailed {
		return RuntimeOperation{}, ErrRuntimeOperationConflict
	}
	s.retried = append(s.retried, failed)
	next := failed
	next.ID, next.Retry, next.Status, next.ExternalRef, next.Version = failed.ID+"-retry", failed.Retry+1, RuntimeStatusPending, "", 1
	next.OperationKey = ReleaseAttemptKey(failed.AssignmentID, failed.Generation, failed.Intent, failed.IntentRevision, next.Retry)
	next.NextAttemptAt = time.Time{}
	s.op = next
	return next, nil
}

func (s *memoryRuntimeOperationStore) Ensure(context.Context, string, int, RuntimeOperationIntent, string, int64) (RuntimeOperation, error) {
	return s.op, nil
}
func (s *memoryRuntimeOperationStore) Load(context.Context, string) (RuntimeOperation, error) {
	return s.op, nil
}
func (s *memoryRuntimeOperationStore) Transition(_ context.Context, op RuntimeOperation, to RuntimeOperationStatus, ref, msg, class string) error {
	if s.fail {
		return errors.New("database unavailable")
	}
	if op.Version != s.op.Version {
		return ErrRuntimeOperationConflict
	}
	s.op.Version++
	s.op.Status = to
	s.op.ExternalRef = ref
	return nil
}

type runtimeProbeRecovery struct {
	keys    []string
	unknown bool
}

func (r *runtimeProbeRecovery) SubmitDestroy(_ context.Context, req DestroyRequest) (OperationReceipt, error) {
	r.keys = append(r.keys, req.OperationKey)
	if r.unknown {
		return OperationReceipt{}, errors.New("lost response")
	}
	return OperationReceipt{ExternalRef: "run"}, nil
}
func (r *runtimeProbeRecovery) ObserveOperation(_ context.Context, ref, topology, key string) (OperationObservation, error) {
	return OperationObservation{ExternalRef: ref, Topology: topology, OperationKey: key, State: OperationStateSucceeded}, nil
}

type cleanupRecovery struct{ deleted, inspected int }

func (c *cleanupRecovery) InspectResources(context.Context, string) ([]RuntimeResource, error) {
	c.inspected++
	if c.deleted > 0 {
		return nil, errors.New("404")
	}
	return nil, nil
}
func (c *cleanupRecovery) DeleteMetadata(context.Context, string) error { c.deleted++; return nil }
func TestRuntimeOperationRepeatedSuspendUsesNewIntentKey(t *testing.T) {
	if RuntimeOperationKey("a", 1, RuntimeIntentSuspend, 1) == RuntimeOperationKey("a", 1, RuntimeIntentSuspend, 2) {
		t.Fatal("repeat suspension reuses old succeeded operation")
	}
}
func TestRuntimeOperationUnknownSubmitReplaysSameKey(t *testing.T) {
	s := &memoryRuntimeOperationStore{op: RuntimeOperation{Status: RuntimeStatusPending, OperationKey: "stable", Topology: "cf"}}
	r := &runtimeProbeRecovery{unknown: true}
	e := NewRuntimeOperationExecutor(s, r, &cleanupRecovery{})
	for range 2 {
		if e.Step(context.Background(), "id") == nil {
			t.Fatal("expected failure")
		}
	}
	if len(r.keys) != 2 || r.keys[0] != r.keys[1] {
		t.Fatal(r.keys)
	}
}
func TestRuntimeOperationDeleteCrashResumesWithoutInventory404(t *testing.T) {
	s := &memoryRuntimeOperationStore{op: RuntimeOperation{Status: RuntimeStatusDestroyed, ExternalRef: "run", Version: 1}}
	c := &cleanupRecovery{}
	e := NewRuntimeOperationExecutor(s, &runtimeProbeRecovery{}, c)
	ctx := context.Background()
	if err := e.Step(ctx, "id"); err != nil {
		t.Fatal(err)
	}
	s.fail = true
	if e.Step(ctx, "id") == nil {
		t.Fatal("expected persistence failure")
	}
	s.fail = false
	if err := e.Step(ctx, "id"); err != nil {
		t.Fatal(err)
	}
	if s.op.Status != RuntimeStatusSucceeded || c.inspected != 1 || c.deleted != 2 {
		t.Fatal(s.op, c)
	}
}
func TestRuntimeOperationMissingCleanupNeverSucceeds(t *testing.T) {
	s := &memoryRuntimeOperationStore{op: RuntimeOperation{Status: RuntimeStatusDestroyed}}
	if NewRuntimeOperationExecutor(s, &runtimeProbeRecovery{}, nil).Step(context.Background(), "id") == nil {
		t.Fatal("nil cleanup accepted")
	}
}
func TestRuntimeOperationEveryCrashBoundaryResumes(t *testing.T) {
	s := &memoryRuntimeOperationStore{op: RuntimeOperation{Status: RuntimeStatusPending, Topology: "cf", OperationKey: "key", Version: 1, Intent: RuntimeIntentSuspend}}
	r := &runtimeProbeRecovery{}
	c := &cleanupRecovery{}
	for range 4 {
		e := NewRuntimeOperationExecutor(s, r, c)
		s.fail = true
		if e.Step(context.Background(), "id") == nil {
			t.Fatal("expected crash")
		}
		s.fail = false
		if err := NewRuntimeOperationExecutor(s, r, c).Step(context.Background(), "id"); err != nil {
			t.Fatal(err)
		}
	}
	if s.op.Status != RuntimeStatusSucceeded || c.deleted != 2 {
		t.Fatal(s.op, c)
	}
}

// Unavailable/unknown observations and cancelled writes cannot manufacture
// cleanup evidence, including after the provider has accepted a request.
type uncertainRuntime struct {
	state OperationState
	err   error
}

func (r uncertainRuntime) SubmitDestroy(context.Context, DestroyRequest) (OperationReceipt, error) {
	return OperationReceipt{}, r.err
}
func (r uncertainRuntime) ObserveOperation(_ context.Context, ref, topology, key string) (OperationObservation, error) {
	return OperationObservation{ExternalRef: ref, Topology: topology, OperationKey: key, State: r.state}, r.err
}
func TestRuntimeOperationUnknownAndCancelledObservationDoNotCleanup(t *testing.T) {
	for _, test := range []struct {
		name  string
		state OperationState
		err   error
	}{
		{"unknown", OperationStateUnknown, nil}, {"missing run", OperationStateUnknown, errors.New("404")}, {"cancelled request", OperationStateUnknown, context.Canceled},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := &memoryRuntimeOperationStore{op: RuntimeOperation{Status: RuntimeStatusSubmitted, ExternalRef: "run", Topology: "cf", OperationKey: "key"}}
			c := &cleanupRecovery{}
			if err := NewRuntimeOperationExecutor(s, uncertainRuntime{test.state, test.err}, c).Step(context.Background(), "id"); err == nil {
				t.Fatal("uncertain observation accepted")
			}
			if s.op.Status != RuntimeStatusSubmitted || c.inspected != 0 || c.deleted != 0 {
				t.Fatal(s.op, c)
			}
		})
	}
}

// A cancelled or failed release run is recorded as failed and keeps its
// topology. It is never treated as released, and it is not submitted again
// within the same step.
func TestRuntimeOperationProviderCancellationIsRecordedAsFailedNotReleased(t *testing.T) {
	s := &memoryRuntimeOperationStore{op: RuntimeOperation{Status: RuntimeStatusSubmitted, ExternalRef: "run", Topology: "cf", OperationKey: "key"}}
	c := &cleanupRecovery{}
	e := NewRuntimeOperationExecutor(s, uncertainRuntime{state: OperationStateCancelled}, c)
	if err := e.Step(context.Background(), "id"); err != nil {
		t.Fatal(err)
	}
	if s.op.Status != RuntimeStatusFailed {
		t.Fatal(s.op)
	}
	if c.inspected != 0 || c.deleted != 0 || len(s.retried) != 0 {
		t.Fatal(c, s.retried)
	}
}

func (s *memoryRuntimeOperationStore) FindUnfinished(context.Context, string) (*RuntimeOperation, error) {
	return &s.op, nil
}
func (s *memoryRuntimeOperationStore) FindLatest(context.Context, string) (*RuntimeOperation, error) {
	if s.op.ID == "" {
		return nil, nil
	}
	return &s.op, nil
}
func (s *memoryRuntimeOperationStore) ResolveAbsentRelease(_ context.Context, op RuntimeOperation) error {
	if s.fail {
		return errors.New("database unavailable")
	}
	s.op.Status = RuntimeStatusSucceeded
	s.op.ExternalRef = ""
	s.op.Version++
	return nil
}
func (s *memoryRuntimeOperationStore) RecordRetry(ctx context.Context, op RuntimeOperation, code string) error {
	return ctx.Err()
}
func TestRuntimeOperationBackoffSkipsProvider(t *testing.T) {
	s := &memoryRuntimeOperationStore{op: RuntimeOperation{Status: RuntimeStatusPending, NextAttemptAt: time.Now().Add(time.Hour)}}
	r := &runtimeProbeRecovery{}
	if err := NewRuntimeOperationExecutor(s, r, &cleanupRecovery{}).Step(context.Background(), "id"); err != nil {
		t.Fatal(err)
	}
	if len(r.keys) != 0 {
		t.Fatal("retry ran before due")
	}
}

type retryCaptureStore struct {
	memoryRuntimeOperationStore
	code      string
	cancelled bool
	bounded   bool
}

func (s *retryCaptureStore) RecordRetry(ctx context.Context, op RuntimeOperation, code string) error {
	s.code = code
	s.cancelled = ctx.Err() != nil
	_, s.bounded = ctx.Deadline()
	return nil
}
func TestRuntimeOperationCancelledRetryUsesBoundedDetachedContext(t *testing.T) {
	s := &retryCaptureStore{memoryRuntimeOperationStore: memoryRuntimeOperationStore{op: RuntimeOperation{Status: RuntimeStatusPending}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := NewRuntimeOperationExecutor(s, uncertainRuntime{err: context.Canceled}, &cleanupRecovery{}).Step(ctx, "id")
	if !errors.Is(err, context.Canceled) || s.code != "request_interrupted" || s.cancelled || !s.bounded {
		t.Fatal(err, s)
	}
}

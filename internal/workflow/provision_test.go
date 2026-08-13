package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/stretchr/testify/require"
)

func TestProvisionerPersistsEachProviderPhaseBeforeRetry(t *testing.T) {
	store, revision, box := provisionFixture(t)
	provider := &scriptedProvider{}
	handler := NewProvisioner(store, store, provider)
	job := core.ProvisionJob{SandboxID: box.ID(), Generation: box.Generation()}

	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry) // pending -> provisioning
	require.Equal(t, 0, provider.calls)

	err := handler.Handle(context.Background(), job) // provision mutation -> operation persisted
	require.ErrorIs(t, err, ErrRetry)
	require.Equal(t, 1, provider.provisionCalls)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.NotEmpty(t, persisted.ProviderOperation().ExternalID)

	err = handler.Handle(context.Background(), job) // observe phase only
	require.ErrorIs(t, err, ErrRetry)
	require.Equal(t, 1, provider.provisionCalls)
	require.Equal(t, 1, provider.observeCalls)
	require.Equal(t, revision.ID, persisted.RevisionID())
}

func TestProvisionerHealthGatesReadyAndEmitsEvent(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{observeSucceeded: true, healthy: true}
	handler := NewProvisioner(store, store, provider)
	job := core.ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.NoError(t, handler.Handle(context.Background(), job))
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, core.SandboxReady, persisted.State())
	require.Equal(t, []core.EventType{core.EventSandboxReady}, store.events)
}

func TestProvisionerPersistsAmbiguousOperationBeforeObserving(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{provisionErr: core.ErrAmbiguousOperation}
	handler := NewProvisioner(store, store, provider)
	job := core.ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.NotEmpty(t, persisted.ProviderOperation().ExternalID)
	require.Equal(t, 0, provider.observeCalls)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.Equal(t, 1, provider.observeCalls)
}

func TestProvisionerQuarantinesAmbiguousResultWithoutStableOperation(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{provisionErr: core.ErrAmbiguousOperation, returnNoOperation: true}
	handler := NewProvisioner(store, store, provider)
	job := core.ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	err := handler.Handle(context.Background(), job)
	require.ErrorIs(t, err, ErrDiscard)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, core.SandboxQuarantined, persisted.State())
	require.Contains(t, persisted.QuarantineReason(), "stable provider operation")
}

func TestProvisionerQuarantinesPermanentFailure(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{provisionErr: core.ErrProviderPermanent, returnNoOperation: true}
	handler := NewProvisioner(store, store, provider)
	job := core.ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrDiscard)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, core.SandboxQuarantined, persisted.State())
	require.Equal(t, []core.EventType{core.EventSandboxQuarantined}, store.events)
}

func TestProvisionerQuarantinesPermanentObservationFailure(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{observeErr: core.ErrProviderPermanent}
	handler := NewProvisioner(store, store, provider)
	job := core.ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrDiscard)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, core.SandboxQuarantined, persisted.State())
}

func TestProvisionerFinalizesExhaustedUnclassifiedFailure(t *testing.T) {
	store, _, box := provisionFixture(t)
	h := NewProvisioner(store, store, &scriptedProvider{})
	require.NoError(t, h.FinalizeFailure(context.Background(), core.ProvisionJob{SandboxID: box.ID(), Generation: 1}, errors.New("persistent unknown error")))
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, core.SandboxQuarantined, persisted.State())
	require.Equal(t, []core.EventType{core.EventSandboxQuarantined}, store.events)
}

func TestProvisionerIgnoresStaleGenerationFinalization(t *testing.T) {
	store, _, box := provisionFixture(t)
	snapshot := box.Snapshot()
	snapshot.Generation = 2
	newer, err := core.RehydrateSandbox(snapshot)
	require.NoError(t, err)
	store.sandboxes[box.ID()] = newer
	h := NewProvisioner(store, store, &scriptedProvider{})
	require.NoError(t, h.FinalizeFailure(context.Background(), core.ProvisionJob{SandboxID: box.ID(), Generation: 1}, errors.New("old")))
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, core.SandboxPending, persisted.State())
	require.Empty(t, store.events)
}

func TestConcurrentProvisionHandlersMutateProviderOnce(t *testing.T) {
	store, _, box := provisionFixture(t)
	require.NoError(t, box.MarkProvisioning())
	store.sandboxes[box.ID()] = box
	provider := &scriptedProvider{}
	a := NewProvisioner(store, store, provider)
	b := NewProvisioner(store, store, provider)
	start := make(chan struct{})
	errs := make(chan error, 2)
	for _, h := range []*Provisioner{a, b} {
		go func(h *Provisioner) {
			<-start
			errs <- h.Handle(context.Background(), core.ProvisionJob{SandboxID: box.ID(), Generation: 1})
		}(h)
	}
	close(start)
	require.ErrorIs(t, <-errs, ErrRetry)
	require.ErrorIs(t, <-errs, ErrRetry)
	require.Equal(t, 1, provider.provisionCalls)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, "op-a", persisted.ProviderOperation().ExternalID)
}

func provisionFixture(t *testing.T) (*workflowMemoryStore, core.ScenarioRevision, core.Sandbox) {
	t.Helper()
	revision, err := core.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	box, err := core.NewSandbox("box-a", revision.ID, revision.Provider)
	require.NoError(t, err)
	return &workflowMemoryStore{memoryStore: memoryStore{revisions: map[string]core.ScenarioRevision{revision.ID: revision}, sandboxes: map[string]core.Sandbox{box.ID(): box}}}, revision, box
}

type workflowMemoryStore struct {
	memoryStore
	events []core.EventType
}

func (m *workflowMemoryStore) UpdateSandboxWithEvent(ctx context.Context, box core.Sandbox, expected int64, event core.EventType, payload []byte) error {
	if !json.Valid(payload) {
		return errors.New("invalid payload")
	}
	if err := m.UpdateSandbox(ctx, box, expected); err != nil {
		return err
	}
	m.events = append(m.events, event)
	return nil
}

type scriptedProvider struct {
	calls, provisionCalls, observeCalls, healthCalls int
	provisionErr                                     error
	returnNoOperation                                bool
	observeSucceeded                                 bool
	observeErr                                       error
	healthy                                          bool
}

func (p *scriptedProvider) Provision(context.Context, core.ProvisionRequest) (core.ProviderOperation, error) {
	p.calls++
	p.provisionCalls++
	if p.returnNoOperation {
		return core.ProviderOperation{}, p.provisionErr
	}
	h, _ := core.NewProviderHandle(json.RawMessage(`{"resource":"box-a"}`))
	return core.ProviderOperation{ExternalID: "op-a", InstanceKey: "instance-a", Status: core.OperationPending, Handle: h}, p.provisionErr
}
func (p *scriptedProvider) ObserveOperation(_ context.Context, op core.ProviderOperation) (core.ProviderOperation, error) {
	p.calls++
	p.observeCalls++
	if p.observeSucceeded {
		op.Status = core.OperationSucceeded
	} else {
		op.Status = core.OperationRunning
	}
	return op, p.observeErr
}
func (p *scriptedProvider) Health(context.Context, core.ProviderHandle) (core.HealthObservation, error) {
	p.calls++
	p.healthCalls++
	status := core.HealthUnknown
	if p.healthy {
		status = core.HealthHealthy
	}
	return core.HealthObservation{Status: status, ObservedAt: time.Now()}, nil
}

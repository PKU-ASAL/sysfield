package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/stretchr/testify/require"
)

func TestProvisionerPersistsEachProviderPhaseBeforeRetry(t *testing.T) {
	store, revision, box := provisionFixture(t)
	provider := &scriptedProvider{}
	handler := NewProvisioner(store, store, store, provider)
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

func TestProvisionerPassesGenerationLeaseCIDRToProvider(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{}
	handler := NewProvisioner(store, store, store, provider)
	job := core.ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.Contains(t, string(provider.provisionRevision.Content()), "10.23.41.0/24")
}

func TestProvisionerQuarantinesCoolingLeaseWithoutCallingProvider(t *testing.T) {
	store, _, box := provisionFixture(t)
	released := time.Now().UTC()
	reusable := released.Add(10 * time.Minute)
	cooling, err := core.RehydrateNetworkLease(core.NetworkLeaseSnapshot{
		SandboxID: box.ID(), Generation: box.Generation(), Provider: box.Provider(),
		AddressSpace: netip.MustParsePrefix("10.0.0.0/8"), SubnetCIDR: netip.MustParsePrefix("10.23.41.0/24"),
		State: core.NetworkLeaseCooling, CreatedAt: released.Add(-time.Minute), ReleasedAt: &released, ReusableAt: &reusable,
	})
	require.NoError(t, err)
	store.leases[fmt.Sprintf("%s/%d", box.ID(), box.Generation())] = cooling
	provider := &scriptedProvider{}
	handler := NewProvisioner(store, store, store, provider)

	job := core.ProvisionJob{SandboxID: box.ID(), Generation: box.Generation()}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.Error(t, handler.Handle(context.Background(), job))
	require.Equal(t, 0, provider.provisionCalls)
	quarantined, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, core.SandboxQuarantined, quarantined.State())
}

func TestProvisionerHealthHandsOffToDurableInitialization(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{observeSucceeded: true, healthy: true}
	handler := NewProvisioner(store, store, store, provider)
	job := core.ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.NoError(t, handler.Handle(context.Background(), job))
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, core.SandboxInitializing, persisted.State())
	require.Equal(t, []core.EventType{core.EventSandboxInitializing}, store.events)
	require.Len(t, store.intents, 1)
	require.Equal(t, "initialize:box-a:1", store.intents[0].Key)
	require.Equal(t, "initialize_sandbox", store.intents[0].Type)
	require.JSONEq(t, `{"sandbox_id":"box-a","generation":1}`, string(store.intents[0].Payload))
}

func TestProvisionerPersistsAmbiguousOperationBeforeObserving(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{provisionErr: core.ErrAmbiguousOperation}
	handler := NewProvisioner(store, store, store, provider)
	job := core.ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.NotEmpty(t, persisted.ProviderOperation().ExternalID)
	require.Equal(t, 0, provider.observeCalls)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.Equal(t, 1, provider.observeCalls)
}

func TestProvisionerRetriesCreateAfterProviderConfirmsAmbiguousOperationAbsent(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{provisionErr: core.ErrAmbiguousOperation, observeErr: core.ErrProviderOperationNotFound}
	handler := NewProvisioner(store, store, store, provider)
	job := core.ProvisionJob{SandboxID: box.ID(), Generation: 1}

	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	persisted, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Empty(t, persisted.ProviderOperation().ExternalID)

	provider.provisionErr = nil
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.Equal(t, 2, provider.provisionCalls)
}

func TestProvisionerQuarantinesAmbiguousResultWithoutStableOperation(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{provisionErr: core.ErrAmbiguousOperation, returnNoOperation: true}
	handler := NewProvisioner(store, store, store, provider)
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
	handler := NewProvisioner(store, store, store, provider)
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
	handler := NewProvisioner(store, store, store, provider)
	job := core.ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrDiscard)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, core.SandboxQuarantined, persisted.State())
}

func TestProvisionerFinalizesExhaustedUnclassifiedFailure(t *testing.T) {
	store, _, box := provisionFixture(t)
	h := NewProvisioner(store, store, store, &scriptedProvider{})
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
	h := NewProvisioner(store, store, store, &scriptedProvider{})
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
	a := NewProvisioner(store, store, store, provider)
	b := NewProvisioner(store, store, store, provider)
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
	revision, err := core.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte("topology ${CYBERFIELD_INSTANCE_CIDR}"))
	require.NoError(t, err)
	box, err := core.NewSandbox("box-a", revision.ID, revision.Provider)
	require.NoError(t, err)
	lease, err := core.RehydrateNetworkLease(core.NetworkLeaseSnapshot{SandboxID: box.ID(), Generation: box.Generation(), Provider: box.Provider(), AddressSpace: netip.MustParsePrefix("10.0.0.0/8"), SubnetCIDR: netip.MustParsePrefix("10.23.41.0/24"), State: core.NetworkLeaseActive, CreatedAt: time.Now().UTC()})
	require.NoError(t, err)
	return &workflowMemoryStore{memoryStore: memoryStore{revisions: map[string]core.ScenarioRevision{revision.ID: revision}, sandboxes: map[string]core.Sandbox{box.ID(): box}, leases: map[string]core.NetworkLease{fmt.Sprintf("%s/%d", box.ID(), box.Generation()): lease}}}, revision, box
}

type workflowMemoryStore struct {
	memoryStore
	events          []core.EventType
	intents         []core.JobIntent
	initializations map[string]core.Initialization
	generated       map[string]core.GeneratedValueInstance
	completeCalls   int
	failCalls       int
	handoffCalls    int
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

func (m *workflowMemoryStore) UpdateSandboxWithEventAndJobIntent(ctx context.Context, box core.Sandbox, expected int64, event core.EventType, payload []byte, intent core.JobIntent) error {
	if intent.Key == "" || intent.Type == "" || !json.Valid(intent.Payload) {
		return errors.New("invalid job intent")
	}
	if err := m.UpdateSandboxWithEvent(ctx, box, expected, event, payload); err != nil {
		return err
	}
	m.intents = append(m.intents, intent)
	return nil
}

func (m *workflowMemoryStore) CompleteInitialization(ctx context.Context, initialization core.Initialization, expectedInitialization int64, box core.Sandbox, expectedSandbox int64, keys []string, event core.EventType, payload []byte) error {
	m.completeCalls++
	if initialization.Version == expectedInitialization {
		current, err := m.GetInitialization(ctx, initialization.SandboxID, initialization.Generation)
		if err != nil || current.Version != expectedInitialization || current.State != core.InitializationVerified {
			return core.ErrConflict
		}
	} else {
		if err := m.UpdateInitialization(ctx, initialization, expectedInitialization); err != nil {
			return err
		}
	}
	for _, definitionKey := range keys {
		key := fmt.Sprintf("%s/%d/%s", box.ID(), box.Generation(), definitionKey)
		value, ok := m.generated[key]
		if !ok || value.State != core.GeneratedValueActive {
			return core.ErrConflict
		}
		value.State = core.GeneratedValueVerified
		m.generated[key] = value
	}
	return m.UpdateSandboxWithEvent(ctx, box, expectedSandbox, event, payload)
}

func (m *workflowMemoryStore) FailInitialization(ctx context.Context, initialization core.Initialization, expectedInitialization int64, box core.Sandbox, expectedSandbox int64, event core.EventType, payload []byte) error {
	m.failCalls++
	if err := m.UpdateInitialization(ctx, initialization, expectedInitialization); err != nil {
		return err
	}
	return m.UpdateSandboxWithEvent(ctx, box, expectedSandbox, event, payload)
}

func (m *workflowMemoryStore) HandoffInitialization(ctx context.Context, initialization core.Initialization, expectedInitialization int64, box core.Sandbox, expectedSandbox int64, event core.EventType, payload []byte, intent core.JobIntent) error {
	m.handoffCalls++
	if err := m.UpdateInitialization(ctx, initialization, expectedInitialization); err != nil {
		return err
	}
	return m.UpdateSandboxWithEventAndJobIntent(ctx, box, expectedSandbox, event, payload, intent)
}

type scriptedProvider struct {
	calls, provisionCalls, observeCalls, healthCalls int
	provisionErr                                     error
	returnNoOperation                                bool
	observeSucceeded                                 bool
	observeErr                                       error
	healthy                                          bool
	provisionRevision                                core.ScenarioRevision
}

func (p *scriptedProvider) Provision(_ context.Context, request core.ProvisionRequest) (core.ProviderOperation, error) {
	p.calls++
	p.provisionCalls++
	p.provisionRevision = request.Revision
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

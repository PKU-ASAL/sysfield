package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/stretchr/testify/require"
)

func TestProvisionerPersistsEachProviderPhaseBeforeRetry(t *testing.T) {
	store, revision, box := provisionFixture(t)
	provider := &scriptedProvider{}
	handler := NewProvisioner(store, store, store, provider)
	job := ProvisionJob{SandboxID: box.ID(), Generation: box.Generation()}

	err := handler.Handle(context.Background(), job) // identity persisted -> provision mutation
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

func TestProvisionerPersistsDeterministicIdentityBeforeProviderMutation(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &identityCheckingProvider{store: store}
	handler := NewProvisioner(store, store, store, provider)

	err := handler.Handle(context.Background(), ProvisionJob{SandboxID: box.ID(), Generation: box.Generation()})

	require.ErrorIs(t, err, ErrRetry)
	require.True(t, provider.identityWasDurable, "provider mutation crossed the boundary before identity was durable")
	persisted, getErr := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, getErr)
	require.Equal(t, "op-a", persisted.ProviderOperation().ExternalID)
	require.Equal(t, "instance-a", persisted.ProviderInstanceKey())
}

func TestProvisionerPassesGenerationLeaseCIDRToProvider(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{}
	handler := NewProvisioner(store, store, store, provider)
	job := ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.Contains(t, string(provider.provisionRevision.Content()), "10.23.41.0/24")
}

func TestProvisionerQuarantinesCoolingLeaseWithoutCallingProvider(t *testing.T) {
	store, _, box := provisionFixture(t)
	released := time.Now().UTC()
	reusable := released.Add(10 * time.Minute)
	cooling, err := RehydrateNetworkLease(NetworkLeaseSnapshot{
		SandboxID: box.ID(), Generation: box.Generation(), Provider: box.Provider(),
		AddressSpace: netip.MustParsePrefix("10.0.0.0/8"), SubnetCIDR: netip.MustParsePrefix("10.23.41.0/24"),
		State: NetworkLeaseCooling, CreatedAt: released.Add(-time.Minute), ReleasedAt: &released, ReusableAt: &reusable,
	})
	require.NoError(t, err)
	store.leases[fmt.Sprintf("%s/%d", box.ID(), box.Generation())] = cooling
	provider := &scriptedProvider{}
	handler := NewProvisioner(store, store, store, provider)

	job := ProvisionJob{SandboxID: box.ID(), Generation: box.Generation()}
	require.Error(t, handler.Handle(context.Background(), job))
	require.Equal(t, 0, provider.provisionCalls)
	quarantined, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, SandboxQuarantined, quarantined.State())
}

func TestProvisionerHealthHandsOffToDurableInitialization(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{observeSucceeded: true, healthy: true}
	handler := NewProvisioner(store, store, store, provider)
	job := ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.NoError(t, handler.Handle(context.Background(), job))
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, SandboxInitializing, persisted.State())
	require.Equal(t, []EventType{EventSandboxInitializing}, store.events)
	require.Len(t, store.intents, 1)
	require.Equal(t, "initialize:box-a:1", store.intents[0].Key)
	require.Equal(t, "initialize_sandbox", store.intents[0].Type)
	require.JSONEq(t, `{"sandbox_id":"box-a","generation":1}`, string(store.intents[0].Payload))
}

func TestProvisionerPersistsAmbiguousOperationBeforeObserving(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{provisionErr: ErrAmbiguousOperation}
	handler := NewProvisioner(store, store, store, provider)
	job := ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.NotEmpty(t, persisted.ProviderOperation().ExternalID)
	require.Equal(t, 0, provider.observeCalls)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.Equal(t, 1, provider.observeCalls)
}

func TestProvisionerRetriesCreateAfterProviderConfirmsAmbiguousOperationAbsent(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{provisionErr: ErrAmbiguousOperation, observeErr: ErrProviderOperationNotFound}
	handler := NewProvisioner(store, store, store, provider)
	job := ProvisionJob{SandboxID: box.ID(), Generation: 1}

	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	persisted, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Empty(t, persisted.ProviderOperation().ExternalID)

	provider.provisionErr = nil
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.Equal(t, 2, provider.provisionCalls)
}

func TestProvisionerUsesPreparedIdentityWhenAmbiguousResultHasNoBody(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{provisionErr: ErrAmbiguousOperation, returnNoOperation: true}
	handler := NewProvisioner(store, store, store, provider)
	job := ProvisionJob{SandboxID: box.ID(), Generation: 1}
	err := handler.Handle(context.Background(), job)
	require.ErrorIs(t, err, ErrRetry)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, SandboxProvisioning, persisted.State())
	require.Equal(t, "op-a", persisted.ProviderOperation().ExternalID)
}

func TestProvisionerQuarantinesPermanentFailure(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{provisionErr: ErrProviderPermanent, returnNoOperation: true}
	handler := NewProvisioner(store, store, store, provider)
	job := ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrDiscard)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, SandboxQuarantined, persisted.State())
	require.Equal(t, []EventType{EventSandboxQuarantined}, store.events)
}

func TestProvisionerQuarantinesPermanentObservationFailure(t *testing.T) {
	store, _, box := provisionFixture(t)
	provider := &scriptedProvider{observeErr: ErrProviderPermanent}
	handler := NewProvisioner(store, store, store, provider)
	job := ProvisionJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, handler.Handle(context.Background(), job), ErrDiscard)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, SandboxQuarantined, persisted.State())
}

func TestProvisionerFinalizesExhaustedUnclassifiedFailure(t *testing.T) {
	store, _, box := provisionFixture(t)
	h := NewProvisioner(store, store, store, &scriptedProvider{})
	require.NoError(t, h.FinalizeFailure(context.Background(), ProvisionJob{SandboxID: box.ID(), Generation: 1}, errors.New("persistent unknown error")))
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, SandboxQuarantined, persisted.State())
	require.Equal(t, []EventType{EventSandboxQuarantined}, store.events)
}

func TestProvisionerIgnoresStaleGenerationFinalization(t *testing.T) {
	store, _, box := provisionFixture(t)
	snapshot := box.Snapshot()
	snapshot.Generation = 2
	newer, err := RehydrateSandbox(snapshot)
	require.NoError(t, err)
	store.sandboxes[box.ID()] = newer
	h := NewProvisioner(store, store, store, &scriptedProvider{})
	require.NoError(t, h.FinalizeFailure(context.Background(), ProvisionJob{SandboxID: box.ID(), Generation: 1}, errors.New("old")))
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, SandboxPending, persisted.State())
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
			errs <- h.Handle(context.Background(), ProvisionJob{SandboxID: box.ID(), Generation: 1})
		}(h)
	}
	close(start)
	require.ErrorIs(t, <-errs, ErrRetry)
	require.ErrorIs(t, <-errs, ErrRetry)
	require.Equal(t, 1, provider.provisionCalls)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, "op-a", persisted.ProviderOperation().ExternalID)
}

func provisionFixture(t *testing.T) (*workflowMemoryStore, scenario.ScenarioRevision, Sandbox) {
	t.Helper()
	revision, err := scenario.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte("topology ${CYBERFIELD_INSTANCE_CIDR}"))
	require.NoError(t, err)
	box, err := NewSandbox("box-a", revision.ID, revision.Provider)
	require.NoError(t, err)
	lease, err := RehydrateNetworkLease(NetworkLeaseSnapshot{SandboxID: box.ID(), Generation: box.Generation(), Provider: box.Provider(), AddressSpace: netip.MustParsePrefix("10.0.0.0/8"), SubnetCIDR: netip.MustParsePrefix("10.23.41.0/24"), State: NetworkLeaseActive, CreatedAt: time.Now().UTC()})
	require.NoError(t, err)
	return &workflowMemoryStore{memoryStore: memoryStore{revisions: map[string]scenario.ScenarioRevision{revision.ID: revision}, sandboxes: map[string]Sandbox{box.ID(): box}, leases: map[string]NetworkLease{fmt.Sprintf("%s/%d", box.ID(), box.Generation()): lease}}}, revision, box
}

type workflowMemoryStore struct {
	memoryStore
	events  []EventType
	intents []JobIntent
	updates []ProviderOperation
}

func (m *workflowMemoryStore) UpdateSandbox(ctx context.Context, box Sandbox, expected int64) error {
	if err := m.memoryStore.UpdateSandbox(ctx, box, expected); err != nil {
		return err
	}
	m.updates = append(m.updates, box.ProviderOperation())
	return nil
}

func (m *workflowMemoryStore) UpdateSandboxWithEvent(ctx context.Context, box Sandbox, expected int64, event EventType, payload []byte) error {
	if !json.Valid(payload) {
		return errors.New("invalid payload")
	}
	if err := m.UpdateSandbox(ctx, box, expected); err != nil {
		return err
	}
	m.events = append(m.events, event)
	return nil
}

func (m *workflowMemoryStore) UpdateSandboxWithEventAndJobIntent(ctx context.Context, box Sandbox, expected int64, event EventType, payload []byte, intent JobIntent) error {
	if intent.Key == "" || intent.Type == "" || !json.Valid(intent.Payload) {
		return errors.New("invalid job intent")
	}
	if err := m.UpdateSandboxWithEvent(ctx, box, expected, event, payload); err != nil {
		return err
	}
	m.intents = append(m.intents, intent)
	return nil
}

type scriptedProvider struct {
	calls, provisionCalls, observeCalls, healthCalls int
	provisionErr                                     error
	returnNoOperation                                bool
	observeSucceeded                                 bool
	observeErr                                       error
	healthy                                          bool
	provisionRevision                                scenario.ScenarioRevision
}

func (p *scriptedProvider) PrepareProvision(ProvisionRequest) (ProviderOperation, error) {
	h, _ := NewProviderHandle(json.RawMessage(`{"resource":"box-a"}`))
	return ProviderOperation{ExternalID: "op-a", InstanceKey: "instance-a", Status: OperationPending, Handle: h}, nil
}

func (p *scriptedProvider) Provision(_ context.Context, request ProvisionRequest) (ProviderOperation, error) {
	p.calls++
	p.provisionCalls++
	p.provisionRevision = request.Revision
	if p.returnNoOperation {
		return ProviderOperation{}, p.provisionErr
	}
	h, _ := NewProviderHandle(json.RawMessage(`{"resource":"box-a"}`))
	return ProviderOperation{ExternalID: "op-a", InstanceKey: "instance-a", Status: OperationPending, Handle: h}, p.provisionErr
}
func (p *scriptedProvider) ObserveOperation(_ context.Context, op ProviderOperation) (ProviderOperation, error) {
	p.calls++
	p.observeCalls++
	if p.observeSucceeded {
		op.Status = OperationSucceeded
	} else {
		op.Status = OperationRunning
	}
	return op, p.observeErr
}
func (p *scriptedProvider) Health(context.Context, ProviderHandle) (HealthObservation, error) {
	p.calls++
	p.healthCalls++
	status := HealthUnknown
	if p.healthy {
		status = HealthHealthy
	}
	return HealthObservation{Status: status, ObservedAt: time.Now()}, nil
}

type identityCheckingProvider struct {
	scriptedProvider
	store              *workflowMemoryStore
	identityWasDurable bool
}

func (p *identityCheckingProvider) Provision(ctx context.Context, request ProvisionRequest) (ProviderOperation, error) {
	box, err := p.store.GetSandbox(ctx, request.SandboxID)
	p.identityWasDurable = err == nil && box.ProviderOperation().ExternalID == "op-a" && box.ProviderInstanceKey() == "instance-a"
	return p.scriptedProvider.Provision(ctx, request)
}

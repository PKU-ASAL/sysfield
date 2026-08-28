package sandbox

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDestroyerRecordsConfirmedProviderFailureWithoutClaimingRetriesWereExhausted(t *testing.T) {
	store, _, box := provisionFixture(t)
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"destroy"}`)}
	require.NoError(t, box.BeginProvision(ProviderOperation{
		ExternalID: "provision:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationSucceeded, Handle: handle,
	}))
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	store.sandboxes[box.ID()] = box
	destroyer := NewDestroyer(store, store, &recordingDestroyProvider{})

	err = destroyer.FinalizeFailure(context.Background(), DestroyJob{SandboxID: box.ID(), Generation: destroyGeneration}, &TerminalDestroyError{Cause: errors.New("node cleanup failed")})

	require.NoError(t, err)
	persisted, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, SandboxDestroyFailed, persisted.State())
	require.Equal(t, "provider cleanup failed: node cleanup failed", persisted.QuarantineReason())
}

func TestDestroyerRejectsHandlelessSandboxBecausePendingCancellationMustBeAtomic(t *testing.T) {
	store, _, box := provisionFixture(t)
	leaseGeneration := box.Generation()
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	store.sandboxes[box.ID()] = box
	provider := &recordingDestroyProvider{}

	err = NewDestroyer(store, store, provider).Handle(context.Background(), DestroyJob{
		SandboxID: box.ID(), Generation: destroyGeneration, LeaseGeneration: leaseGeneration,
	})

	require.Error(t, err)
	require.Zero(t, provider.calls)
	persisted, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, SandboxDestroying, persisted.State())
	require.False(t, persisted.ProviderCleanupRequired())
	lease, err := store.GetNetworkLease(context.Background(), box.ID(), leaseGeneration)
	require.NoError(t, err)
	require.Equal(t, NetworkLeaseActive, lease.Snapshot().State)
	require.Empty(t, store.events)
}

func TestDestroyerNeverTreatsAStaleHandlelessJobAsCancellation(t *testing.T) {
	store, _, box := provisionFixture(t)
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	store.sandboxes[box.ID()] = box

	err = NewDestroyer(store, store, &recordingDestroyProvider{}).Handle(context.Background(), DestroyJob{
		SandboxID: box.ID(), Generation: destroyGeneration - 1, LeaseGeneration: destroyGeneration - 1,
	})

	require.ErrorIs(t, err, ErrDiscard)
	persisted, getErr := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, getErr)
	require.Equal(t, SandboxDestroying, persisted.State())
	lease, leaseErr := store.GetNetworkLease(context.Background(), box.ID(), destroyGeneration-1)
	require.NoError(t, leaseErr)
	require.Equal(t, NetworkLeaseActive, lease.Snapshot().State)
}

func TestProviderCleanupRequiredIncludesEveryDurableProviderIdentity(t *testing.T) {
	for _, box := range []Sandbox{
		{providerHandle: ProviderHandle{raw: []byte(`{"topology":"box"}`)}},
		{providerInstanceKey: "provider-instance"},
		{providerOperation: ProviderOperation{ExternalID: "provider-operation"}},
	} {
		require.True(t, box.ProviderCleanupRequired())
	}
	require.False(t, (Sandbox{}).ProviderCleanupRequired())
}

func TestDestroyerReconcilesHandlelessSandboxWithProviderIdentity(t *testing.T) {
	store, _, box := provisionFixture(t)
	leaseGeneration := box.Generation()
	box.providerInstanceKey = "possibly-created-instance"
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	store.sandboxes[box.ID()] = box
	provider := &recordingDestroyProvider{}

	err = NewDestroyer(store, store, provider).Handle(context.Background(), DestroyJob{
		SandboxID: box.ID(), Generation: destroyGeneration, LeaseGeneration: leaseGeneration,
	})

	require.ErrorIs(t, err, ErrRetry)
	require.Zero(t, provider.calls)
	persisted, getErr := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, getErr)
	require.Equal(t, SandboxDestroying, persisted.State())
	lease, leaseErr := store.GetNetworkLease(context.Background(), box.ID(), leaseGeneration)
	require.NoError(t, leaseErr)
	require.Equal(t, NetworkLeaseActive, lease.Snapshot().State)
}

func TestDestroyerPersistsAmbiguousReconciliationHandleBeforeRetry(t *testing.T) {
	store, _, box := provisionFixture(t)
	provisionHandle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"run"}`)}
	require.NoError(t, box.BeginProvision(ProviderOperation{
		ExternalID: "provision:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationSucceeded, Handle: provisionHandle,
	}))
	leaseGeneration := box.Generation()
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	store.sandboxes[box.ID()] = box
	provider := &ambiguousReconcileDestroyProvider{}
	destroyer := NewDestroyer(store, store, provider)
	job := DestroyJob{SandboxID: box.ID(), Generation: destroyGeneration, LeaseGeneration: leaseGeneration}

	require.ErrorIs(t, destroyer.Handle(context.Background(), job), ErrRetry)
	require.ErrorIs(t, destroyer.Handle(context.Background(), job), ErrProviderTransient)
	persisted, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.JSONEq(t, `{"topology":"cf-box-a-g1","phase":"destroy_ambiguous_confirmed_absent"}`, string(persisted.ProviderHandle().RawMessage()))
}

func TestDestroyerPersistsPreparedDestroyBeforeAnyProviderSideEffect(t *testing.T) {
	store, _, box := provisionFixture(t)
	provisionHandle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"run"}`)}
	require.NoError(t, box.BeginProvision(ProviderOperation{
		ExternalID: "provision:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationSucceeded, Handle: provisionHandle,
	}))
	leaseGeneration := box.Generation()
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	store.sandboxes[box.ID()] = box
	provider := &preparedDestroyProvider{store: store}
	destroyer := NewDestroyer(store, store, provider)
	job := DestroyJob{SandboxID: box.ID(), Generation: destroyGeneration, LeaseGeneration: leaseGeneration}

	require.ErrorIs(t, destroyer.Handle(context.Background(), job), ErrRetry)
	require.Zero(t, provider.destroyCalls)
	persisted, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, "destroy:cf-box-a-g1", persisted.ProviderOperation().ExternalID)

	// A fresh worker observes the persisted identity before issuing the one
	// provider mutation. This is the crash boundary after the first delivery.
	require.ErrorIs(t, NewDestroyer(store, store, provider).Handle(context.Background(), job), ErrRetry)
	require.Equal(t, 1, provider.destroyCalls)
	require.True(t, provider.identityWasDurable)
}

func TestDestroyerConvergesRunningProvisionBeforePreparingDestroy(t *testing.T) {
	store, _, box := provisionFixture(t)
	provisionHandle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"run"}`)}
	require.NoError(t, box.BeginProvision(ProviderOperation{
		ExternalID: "provision:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationRunning, Handle: provisionHandle,
	}))
	leaseGeneration := box.Generation()
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	store.sandboxes[box.ID()] = box
	provider := &provisionConvergingDestroyProvider{}
	destroyer := NewDestroyer(store, store, provider)
	job := DestroyJob{SandboxID: box.ID(), Generation: destroyGeneration, LeaseGeneration: leaseGeneration}

	require.ErrorIs(t, destroyer.Handle(context.Background(), job), ErrRetry)
	require.Equal(t, 1, provider.observeCalls)
	require.Zero(t, provider.prepareCalls)
	persisted, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, "provision:cf-box-a-g1", persisted.ProviderOperation().ExternalID)
	require.Equal(t, OperationSucceeded, persisted.ProviderOperation().Status)

	require.ErrorIs(t, destroyer.Handle(context.Background(), job), ErrRetry)
	require.Equal(t, 1, provider.prepareCalls)
	persisted, err = store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, "destroy:cf-box-a-g1", persisted.ProviderOperation().ExternalID)
}

func TestDestroyerPreparesCleanupWhenPriorProvisionIsConfirmedAbsent(t *testing.T) {
	store, _, box := provisionFixture(t)
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"create"}`)}
	require.NoError(t, box.BeginProvision(ProviderOperation{
		ExternalID: "provision:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationPending, Handle: handle,
	}))
	leaseGeneration := box.Generation()
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	store.sandboxes[box.ID()] = box
	provider := &absentProvisionDestroyProvider{}

	destroyer := NewDestroyer(store, store, provider)
	job := DestroyJob{
		SandboxID: box.ID(), Generation: destroyGeneration, LeaseGeneration: leaseGeneration,
	}
	err = destroyer.Handle(context.Background(), job)

	require.ErrorIs(t, err, ErrRetry)
	require.Equal(t, 1, provider.observeCalls)
	require.Zero(t, provider.prepareCalls)
	require.Len(t, store.updates, 1)
	require.Equal(t, "provision:cf-box-a-g1", store.updates[0].ExternalID)
	require.Equal(t, OperationFailed, store.updates[0].Status)

	require.ErrorIs(t, destroyer.Handle(context.Background(), job), ErrRetry)
	require.Equal(t, 1, provider.prepareCalls)
	require.Len(t, store.updates, 2)
	require.Equal(t, "destroy:cf-box-a-g1", store.updates[1].ExternalID)
	require.Equal(t, OperationPending, store.updates[1].Status)
	persisted, getErr := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, getErr)
	require.Equal(t, SandboxDestroying, persisted.State())
	require.Equal(t, "destroy:cf-box-a-g1", persisted.ProviderOperation().ExternalID)
}

func TestDestroyerNeverCompletesAnAlreadyFailedDestroyOperation(t *testing.T) {
	store, _, box := provisionFixture(t)
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"destroy"}`)}
	require.NoError(t, box.BeginProvision(ProviderOperation{
		ExternalID: "provision:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationSucceeded, Handle: handle,
	}))
	leaseGeneration := box.Generation()
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	require.NoError(t, box.MarkProviderRun(ProviderOperation{
		ExternalID: "destroy:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationFailed, Handle: handle, Error: "provider cleanup failed",
	}))
	store.sandboxes[box.ID()] = box

	err = NewDestroyer(store, store, &recordingDestroyProvider{}).Handle(context.Background(), DestroyJob{
		SandboxID: box.ID(), Generation: destroyGeneration, LeaseGeneration: leaseGeneration,
	})

	require.EqualError(t, err, "provider cleanup failed")
	persisted, getErr := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, getErr)
	require.Equal(t, SandboxDestroying, persisted.State())
	lease, leaseErr := store.GetNetworkLease(context.Background(), box.ID(), leaseGeneration)
	require.NoError(t, leaseErr)
	require.Equal(t, NetworkLeaseActive, lease.Snapshot().State)
	require.Empty(t, store.events)
}

func TestDestroyerRecoversLegacyJobWithStaleLeaseGeneration(t *testing.T) {
	store, _, box := provisionFixture(t)
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"destroy"}`)}
	require.NoError(t, box.BeginProvision(ProviderOperation{
		ExternalID: "provision:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationSucceeded, Handle: handle,
	}))
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	require.NoError(t, box.MarkProviderRun(ProviderOperation{
		ExternalID: "destroy:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationSucceeded, Handle: handle,
	}))
	store.sandboxes[box.ID()] = box

	err = NewDestroyer(store, store, &recordingDestroyProvider{}).Handle(context.Background(), DestroyJob{
		SandboxID: box.ID(), Generation: destroyGeneration, LeaseGeneration: 2,
	})

	require.NoError(t, err)
	persisted, getErr := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, getErr)
	require.Equal(t, SandboxDestroyed, persisted.State())
	lease, leaseErr := store.GetNetworkLease(context.Background(), box.ID(), 1)
	require.NoError(t, leaseErr)
	require.Equal(t, NetworkLeaseCooling, lease.Snapshot().State)
}

func TestDestroyerResolvesActiveLeaseWhenJobOmitsLeaseGeneration(t *testing.T) {
	store, _, box := provisionFixture(t)
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"destroy"}`)}
	require.NoError(t, box.BeginProvision(ProviderOperation{
		ExternalID: "provision:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationSucceeded, Handle: handle,
	}))
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	require.NoError(t, box.MarkProviderRun(ProviderOperation{
		ExternalID: "destroy:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationSucceeded, Handle: handle,
	}))
	store.sandboxes[box.ID()] = box

	// A job that omits LeaseGeneration must resolve the single active lease
	// rather than guessing generation-1.
	err = NewDestroyer(store, store, &recordingDestroyProvider{}).Handle(context.Background(), DestroyJob{
		SandboxID: box.ID(), Generation: destroyGeneration, LeaseGeneration: 0,
	})

	require.NoError(t, err)
	persisted, getErr := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, getErr)
	require.Equal(t, SandboxDestroyed, persisted.State())
	lease, leaseErr := store.GetNetworkLease(context.Background(), box.ID(), 1)
	require.NoError(t, leaseErr)
	require.Equal(t, NetworkLeaseCooling, lease.Snapshot().State)
}

type recordingDestroyProvider struct{ calls int }

func (p *recordingDestroyProvider) PrepareDestroy(DestroyRequest) (ProviderOperation, error) {
	handle := ProviderHandle{raw: []byte(`{"topology":"possibly-created-instance","phase":"destroy_prepared"}`)}
	return ProviderOperation{ExternalID: "destroy:possibly-created-instance", InstanceKey: "possibly-created-instance", Status: OperationPending, Handle: handle}, nil
}

func (p *recordingDestroyProvider) Destroy(context.Context, DestroyRequest) (ProviderOperation, error) {
	p.calls++
	return ProviderOperation{}, nil
}

type provisionConvergingDestroyProvider struct {
	observeCalls int
	prepareCalls int
}

type absentProvisionDestroyProvider struct {
	observeCalls int
	prepareCalls int
}

func (p *absentProvisionDestroyProvider) PrepareDestroy(DestroyRequest) (ProviderOperation, error) {
	p.prepareCalls++
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"destroy_prepared"}`)}
	return ProviderOperation{ExternalID: "destroy:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationPending, Handle: handle}, nil
}

func (*absentProvisionDestroyProvider) Destroy(context.Context, DestroyRequest) (ProviderOperation, error) {
	return ProviderOperation{}, nil
}

func (p *absentProvisionDestroyProvider) ObserveOperation(_ context.Context, operation ProviderOperation) (ProviderOperation, error) {
	p.observeCalls++
	return operation, ErrProviderOperationNotFound
}

func (p *provisionConvergingDestroyProvider) PrepareDestroy(DestroyRequest) (ProviderOperation, error) {
	p.prepareCalls++
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"destroy_prepared"}`)}
	return ProviderOperation{ExternalID: "destroy:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationPending, Handle: handle}, nil
}

func (*provisionConvergingDestroyProvider) Destroy(context.Context, DestroyRequest) (ProviderOperation, error) {
	return ProviderOperation{}, nil
}

func (p *provisionConvergingDestroyProvider) ObserveOperation(_ context.Context, operation ProviderOperation) (ProviderOperation, error) {
	p.observeCalls++
	operation.Status = OperationSucceeded
	return operation, nil
}

type ambiguousReconcileDestroyProvider struct{}

func (*ambiguousReconcileDestroyProvider) PrepareDestroy(DestroyRequest) (ProviderOperation, error) {
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"destroy_prepared"}`)}
	return ProviderOperation{ExternalID: "destroy:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationPending, Handle: handle}, nil
}

func (*ambiguousReconcileDestroyProvider) Destroy(context.Context, DestroyRequest) (ProviderOperation, error) {
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"destroy_ambiguous"}`)}
	return ProviderOperation{ExternalID: "destroy:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationPending, Handle: handle}, ErrAmbiguousOperation
}

func (*ambiguousReconcileDestroyProvider) ObserveOperation(context.Context, ProviderOperation) (ProviderOperation, error) {
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"destroy_ambiguous_confirmed_absent"}`)}
	return ProviderOperation{ExternalID: "destroy:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationPending, Handle: handle}, ErrProviderTransient
}

type preparedDestroyProvider struct {
	store              *workflowMemoryStore
	destroyCalls       int
	identityWasDurable bool
}

func (*preparedDestroyProvider) PrepareDestroy(DestroyRequest) (ProviderOperation, error) {
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"destroy_prepared"}`)}
	return ProviderOperation{ExternalID: "destroy:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationPending, Handle: handle}, nil
}

func (p *preparedDestroyProvider) Destroy(ctx context.Context, request DestroyRequest) (ProviderOperation, error) {
	p.destroyCalls++
	box, err := p.store.GetSandbox(ctx, request.SandboxID)
	p.identityWasDurable = err == nil && box.ProviderOperation().ExternalID == "destroy:cf-box-a-g1"
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"destroy"}`)}
	return ProviderOperation{ExternalID: "destroy:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationRunning, Handle: handle}, nil
}

func (p *preparedDestroyProvider) ObserveOperation(ctx context.Context, operation ProviderOperation) (ProviderOperation, error) {
	return p.Destroy(ctx, DestroyRequest{SandboxID: "box-a", ProviderHandle: operation.Handle, Generation: 2})
}

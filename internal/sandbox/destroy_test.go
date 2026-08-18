package sandbox

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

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
	require.Equal(t, 1, provider.calls)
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

	require.ErrorIs(t, destroyer.Handle(context.Background(), job), ErrAmbiguousOperation)
	require.ErrorIs(t, destroyer.Handle(context.Background(), job), ErrProviderTransient)
	persisted, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.JSONEq(t, `{"topology":"cf-box-a-g1","phase":"destroy_ambiguous_confirmed_absent"}`, string(persisted.ProviderHandle().RawMessage()))
}

type recordingDestroyProvider struct{ calls int }

func (p *recordingDestroyProvider) Destroy(context.Context, DestroyRequest) (ProviderOperation, error) {
	p.calls++
	return ProviderOperation{}, nil
}

type ambiguousReconcileDestroyProvider struct{}

func (*ambiguousReconcileDestroyProvider) Destroy(context.Context, DestroyRequest) (ProviderOperation, error) {
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"destroy_ambiguous"}`)}
	return ProviderOperation{ExternalID: "destroy:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationPending, Handle: handle}, ErrAmbiguousOperation
}

func (*ambiguousReconcileDestroyProvider) ObserveOperation(context.Context, ProviderOperation) (ProviderOperation, error) {
	handle := ProviderHandle{raw: []byte(`{"topology":"cf-box-a-g1","phase":"destroy_ambiguous_confirmed_absent"}`)}
	return ProviderOperation{ExternalID: "destroy:cf-box-a-g1", InstanceKey: "cf-box-a-g1", Status: OperationPending, Handle: handle}, ErrProviderTransient
}

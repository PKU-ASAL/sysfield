package sandbox

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDestroyerCancelsNeverProvisionedSandboxWithoutProviderMutation(t *testing.T) {
	store, _, box := provisionFixture(t)
	leaseGeneration := box.Generation()
	destroyGeneration, err := box.BeginDestroy()
	require.NoError(t, err)
	store.sandboxes[box.ID()] = box
	provider := &recordingDestroyProvider{}

	err = NewDestroyer(store, store, provider).Handle(context.Background(), DestroyJob{
		SandboxID: box.ID(), Generation: destroyGeneration, LeaseGeneration: leaseGeneration,
	})

	require.NoError(t, err)
	require.Zero(t, provider.calls)
	persisted, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, SandboxDestroyed, persisted.State())
	require.False(t, persisted.ProviderCleanupRequired())
	lease, err := store.GetNetworkLease(context.Background(), box.ID(), leaseGeneration)
	require.NoError(t, err)
	require.Equal(t, NetworkLeaseCooling, lease.Snapshot().State)
	require.Equal(t, []EventType{EventSandboxDestroyed}, store.events)

	// A delivered-again River job observes the terminal state and remains a no-op.
	require.NoError(t, NewDestroyer(store, store, provider).Handle(context.Background(), DestroyJob{
		SandboxID: box.ID(), Generation: destroyGeneration, LeaseGeneration: leaseGeneration,
	}))
	require.Zero(t, provider.calls)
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

type recordingDestroyProvider struct{ calls int }

func (p *recordingDestroyProvider) Destroy(context.Context, DestroyRequest) (ProviderOperation, error) {
	p.calls++
	return ProviderOperation{}, nil
}

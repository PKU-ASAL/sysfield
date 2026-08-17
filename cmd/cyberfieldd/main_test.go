package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/netip"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/ingress"
	"github.com/stretchr/testify/require"
)

func TestOnlyWorkerModesConstructWorkerDependencies(t *testing.T) {
	require.False(t, runsWorkers("api"))
	require.True(t, runsWorkers("worker"))
	require.True(t, runsWorkers("all"))
}

type profileCleanupReconcilerStub struct {
	calls  chan struct{}
	result error
}

type ingressReconcilerStub struct {
	active  chan struct{}
	expired chan struct{}
	err     error
}

func (s *ingressReconcilerStub) ReconcileActive(context.Context, int) (int, error) {
	s.active <- struct{}{}
	return 0, s.err
}

func (s *ingressReconcilerStub) ReconcileExpired(context.Context, int) (int, error) {
	s.expired <- struct{}{}
	return 0, s.err
}

func TestIngressReconcileLoopRunsImmediatelyAndSurvivesTransientFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	reconciler := &ingressReconcilerStub{
		active:  make(chan struct{}, 1),
		expired: make(chan struct{}, 1),
		err:     errors.New("temporary database outage"),
	}
	done := make(chan struct{})
	go func() {
		ingressReconcileLoop(ctx, reconciler)
		close(done)
	}()

	select {
	case <-reconciler.active:
	case <-time.After(time.Second):
		t.Fatal("active leases were not reconciled on worker start")
	}
	select {
	case <-reconciler.expired:
	case <-time.After(time.Second):
		t.Fatal("expired leases were not reconciled after active reconciliation failed")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("ingress reconciliation did not stop with context")
	}
}

func (s *profileCleanupReconcilerStub) ReconcileAccessProfileCleanups(context.Context, int) (int, error) {
	s.calls <- struct{}{}
	return 0, s.result
}

func TestProfileCleanupLoopReconcilesImmediatelyAndStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	reconciler := &profileCleanupReconcilerStub{calls: make(chan struct{}, 1)}
	done := make(chan struct{})
	go func() {
		profileCleanupLoop(ctx, reconciler)
		close(done)
	}()

	select {
	case <-reconciler.calls:
	case <-time.After(time.Second):
		t.Fatal("profile cleanup did not reconcile on worker start")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("profile cleanup loop did not stop")
	}
}

type ingressReadinessStub struct {
	health ingress.AgentHealth
	err    error
	calls  int
}

func (s *ingressReadinessStub) Readiness(context.Context) (ingress.AgentHealth, error) {
	s.calls++
	return s.health, s.err
}

func TestEnsureIngressAgentReadyAcceptsMatchingIdentityAcrossNAT(t *testing.T) {
	publicKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32))
	client := &ingressReadinessStub{health: ingress.AgentHealth{
		Ready: true, Interface: "wg-cyberfield", PublicKey: publicKey, ListenPort: 42084,
	}}

	err := ensureIngressAgentReady(context.Background(), client, "wg-cyberfield", publicKey)
	require.NoError(t, err)
	require.Equal(t, 1, client.calls)
}

func TestEnsureIngressAgentReadyRejectsUnavailableOrWrongIdentity(t *testing.T) {
	expectedKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32))
	otherKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{4}, 32))
	for name, client := range map[string]*ingressReadinessStub{
		"readiness error": {err: errors.New("socket unavailable")},
		"not ready":       {health: ingress.AgentHealth{Ready: false, Interface: "wg-cyberfield", PublicKey: expectedKey}},
		"interface":       {health: ingress.AgentHealth{Ready: true, Interface: "wg-other", PublicKey: expectedKey}},
		"public key":      {health: ingress.AgentHealth{Ready: true, Interface: "wg-cyberfield", PublicKey: otherKey}},
	} {
		t.Run(name, func(t *testing.T) {
			err := ensureIngressAgentReady(context.Background(), client, "wg-cyberfield", expectedKey)
			require.Error(t, err)
			require.Equal(t, 1, client.calls)
		})
	}
}

type accessFailureStoreStub struct {
	lease          core.AccessLease
	expected       int64
	revokeRequests int
}

func (*accessFailureStoreStub) CreateAccessLease(context.Context, core.AccessLease) error { return nil }
func (s *accessFailureStoreStub) GetAccessLease(context.Context, string) (core.AccessLease, error) {
	return s.lease, nil
}
func (s *accessFailureStoreStub) UpdateAccessLease(_ context.Context, lease core.AccessLease, expected int64) error {
	s.lease, s.expected = lease, expected
	return nil
}
func (*accessFailureStoreStub) ListAccessLeasesForSandbox(context.Context, string, int64) ([]core.AccessLease, error) {
	return nil, nil
}
func (*accessFailureStoreStub) ListExpiredAccessLeases(context.Context, time.Time, time.Time, string, int) ([]core.AccessLease, error) {
	return nil, nil
}

func (s *accessFailureStoreStub) RequestAccessLeaseRevoke(context.Context, string) (core.AccessLease, error) {
	s.revokeRequests++
	if s.lease.State() != core.AccessRevoking && s.lease.State() != core.AccessRevoked {
		if err := s.lease.BeginRevoke(); err != nil {
			return s.lease, err
		}
	}
	return s.lease, nil
}

func TestFinalizeAccessApplyFailureDurablyRequestsCleanup(t *testing.T) {
	lease, err := core.NewAccessLease("lease-apply", "sandbox-a", "public", "fingerprint", 1, netip.MustParseAddr("10.250.0.2"), netip.MustParsePrefix("10.1.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	store := &accessFailureStoreStub{lease: lease}
	service := &ingress.Service{Leases: store}

	require.NoError(t, finalizeAccessApplyFailure(context.Background(), service, core.AccessJob{LeaseID: lease.ID()}))
	require.Equal(t, 1, store.revokeRequests)
	require.Equal(t, core.AccessRevoking, store.lease.State())
	require.Zero(t, store.expected, "apply cleanup must use the atomic revoke state-and-intent store")
}

func TestFinalizeAccessRevokeFailureKeepsLeaseRevokingForDurableRetry(t *testing.T) {
	lease, err := core.NewAccessLease("lease-a", "sandbox-a", "public", "fingerprint", 1, netip.MustParseAddr("10.250.0.2"), netip.MustParsePrefix("10.1.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	require.NoError(t, lease.BeginRevoke())
	store := &accessFailureStoreStub{lease: lease}

	require.Error(t, finalizeAccessRevokeFailure(context.Background(), store, core.AccessJob{LeaseID: lease.ID()}))
	require.Equal(t, core.AccessRevoking, store.lease.State())
	require.Zero(t, store.expected, "a failed helper cleanup must not become a terminal lease state")
}

func TestFinalizeAccessRevokeFailureRetriesEvenAfterLeaseIsRevoked(t *testing.T) {
	lease, err := core.NewAccessLease("lease-a", "sandbox-a", "public", "fingerprint", 1, netip.MustParseAddr("10.250.0.2"), netip.MustParsePrefix("10.1.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	require.NoError(t, lease.BeginRevoke())
	require.NoError(t, lease.Revoke())
	store := &accessFailureStoreStub{lease: lease, expected: -1}

	require.Error(t, finalizeAccessRevokeFailure(context.Background(), store, core.AccessJob{LeaseID: lease.ID()}))
	require.EqualValues(t, -1, store.expected)
}

var _ core.AccessLeaseRepository = (*accessFailureStoreStub)(nil)
var _ core.AccessLeaseRevokeStore = (*accessFailureStoreStub)(nil)

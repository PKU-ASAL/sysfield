package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	ingressclient "github.com/pku-asal/cyberfield/internal/infra/ingress/client"
	"github.com/pku-asal/cyberfield/internal/infra/postgres"
	sysboxadapter "github.com/pku-asal/cyberfield/internal/infra/sysbox"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/stretchr/testify/require"
)

// River treats cancellation of the context passed to Start as a hard stop: all
// in-flight job contexts are cancelled at once. So the signal context must not
// be handed to Start — that aborted running jobs on every SIGTERM and recorded
// a bogus `context canceled` failure against them — and neither may the
// un-cancellable parent, which would make shutdown unreachable. Workers get
// their own lifetime, and the signal path goes through Stop under a bounded
// SoftStopTimeout.
func TestRiverClientStopsGracefullyInsteadOfHardStopping(t *testing.T) {
	source, err := os.ReadFile("main.go")
	require.NoError(t, err)
	require.NotContains(t, string(source), "client.Start(ctx)", "the signal context makes Start a hard stop")
	require.NotContains(t, string(source), "client.Start(parent)", "parent is never cancelled, so shutdown would be unreachable")
	require.Contains(t, string(source), "client.Start(workerCtx)")
	require.Contains(t, string(source), "client.Stop(shutdown)")
	require.Contains(t, string(source), "SoftStopTimeout: workerSoftStopTimeout")
	require.Greater(t, workerShutdownTimeout, workerSoftStopTimeout,
		"Stop must outlive the soft deadline it is meant to observe")
}

type infrastructureEvidenceStoreStub struct {
	revisions []scenario.ScenarioRevision
	saved     []postgres.InfrastructureEvidence
}

func (s *infrastructureEvidenceStoreStub) ListInfrastructureEvidenceCandidates(context.Context) ([]scenario.ScenarioRevision, error) {
	return s.revisions, nil
}
func (s *infrastructureEvidenceStoreStub) SaveInfrastructureEvidence(_ context.Context, evidence postgres.InfrastructureEvidence) error {
	s.saved = append(s.saved, evidence)
	return nil
}

type infrastructureEvaluatorStub struct {
	hcl    string
	result *sysboxadapter.EvaluationResult
}

func (s *infrastructureEvaluatorStub) Evaluate(_ context.Context, hcl string) (sysboxadapter.EvaluationResult, error) {
	s.hcl = hcl
	if s.result != nil {
		return *s.result, nil
	}
	return sysboxadapter.EvaluationResult{ConfigDigest: strings.Repeat("a", 64), Decision: "ready", PlanValid: true, PlanApplicable: true, EnvelopeComplete: true, AgentID: "host-a", Capabilities: []string{"docker"}, RequiredCPU: 2, AvailableCPU: 32}, nil
}

func TestCollectInfrastructureEvidencePersistsRevisionBoundSnapshot(t *testing.T) {
	revision, err := scenario.NewScenarioRevision("pilot", "sysbox", "topology.hcl", []byte(`cidr = "${CYBERFIELD_INSTANCE_CIDR}"`))
	require.NoError(t, err)
	store := &infrastructureEvidenceStoreStub{revisions: []scenario.ScenarioRevision{revision}}
	evaluator := &infrastructureEvaluatorStub{}
	now := time.Date(2026, 8, 20, 3, 0, 0, 0, time.UTC)

	err = collectInfrastructureEvidence(context.Background(), store, evaluator, now)

	require.NoError(t, err)
	require.NotContains(t, evaluator.hcl, "CYBERFIELD_INSTANCE")
	require.Len(t, store.saved, 1)
	require.Equal(t, revision.ID, store.saved[0].RevisionID)
	require.Equal(t, revision.Digest, store.saved[0].RevisionDigest)
	require.Equal(t, now.Add(2*time.Minute), store.saved[0].ExpiresAt)
}

func TestCollectInfrastructureEvidenceWaitsWithoutPersistingIndeterminateResult(t *testing.T) {
	revision, err := scenario.NewScenarioRevision("pilot-wait", "sysbox", "topology.hcl", []byte(`resource "x" "y" {}`))
	require.NoError(t, err)
	store := &infrastructureEvidenceStoreStub{revisions: []scenario.ScenarioRevision{revision}}
	evaluator := &infrastructureEvaluatorStub{result: &sysboxadapter.EvaluationResult{Decision: "indeterminate", ConfigDigest: strings.Repeat("a", 64)}}

	err = collectInfrastructureEvidence(context.Background(), store, evaluator, time.Now().UTC())

	require.NoError(t, err)
	require.Empty(t, store.saved)
}

func TestCollectInfrastructureEvidenceAdvancesObservationPastFreshGuestEvidence(t *testing.T) {
	revision, err := scenario.NewScenarioRevision("pilot-slow", "sysbox", "topology.hcl", []byte(`resource "x" "y" {}`))
	require.NoError(t, err)
	startedAt := time.Date(2026, 8, 20, 3, 0, 0, 0, time.UTC)
	guestExecAt := startedAt.Add(2 * time.Minute)
	guestFileAt := startedAt.Add(3 * time.Minute)
	store := &infrastructureEvidenceStoreStub{revisions: []scenario.ScenarioRevision{revision}}
	evaluator := &infrastructureEvaluatorStub{result: &sysboxadapter.EvaluationResult{
		ConfigDigest: strings.Repeat("a", 64), Decision: "ready", PlanValid: true, PlanApplicable: true,
		EnvelopeComplete: true, AgentID: "host-a", GuestExecAt: guestExecAt, GuestFileAt: guestFileAt,
	}}

	err = collectInfrastructureEvidence(context.Background(), store, evaluator, startedAt)

	require.NoError(t, err)
	require.Len(t, store.saved, 1)
	require.Equal(t, guestFileAt, store.saved[0].ObservedAt)
	require.Equal(t, guestFileAt.Add(2*time.Minute), store.saved[0].ExpiresAt)
}

func TestOnlyWorkerModesConstructWorkerDependencies(t *testing.T) {
	require.False(t, runsWorkers("api"))
	require.True(t, runsWorkers("worker"))
	require.True(t, runsWorkers("all"))
}

func TestDispatchLoopRetriesAfterTransientDispatcherFailure(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dispatcher := &dispatchLoopStub{
		results: []dispatchResult{
			{err: errors.New("temporary database outage")},
			{n: 1, err: nil},
		},
	}
	errCh := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		dispatchLoop(ctx, dispatcher, errCh)
		close(done)
	}()
	require.Eventually(t, func() bool { return dispatcher.calls() >= 2 }, 3*time.Second, 10*time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("dispatch loop did not stop with context")
	}
	require.Empty(t, errCh)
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
	health ingressclient.Health
	err    error
	calls  int
}

type dispatchResult struct {
	n   int
	err error
}

type dispatchLoopStub struct {
	results []dispatchResult
	index   int
}

func (s *dispatchLoopStub) Dispatch(context.Context, int) (int, error) {
	if s.index >= len(s.results) {
		return 0, nil
	}
	result := s.results[s.index]
	s.index++
	return result.n, result.err
}

func (s *dispatchLoopStub) calls() int {
	return s.index
}

func (s *ingressReadinessStub) Readiness(context.Context) (ingressclient.Health, error) {
	s.calls++
	return s.health, s.err
}

func TestEnsureIngressAgentReadyAcceptsMatchingIdentityAcrossNAT(t *testing.T) {
	publicKey := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{3}, 32))
	client := &ingressReadinessStub{health: ingressclient.Health{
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
		"not ready":       {health: ingressclient.Health{Ready: false, Interface: "wg-cyberfield", PublicKey: expectedKey}},
		"interface":       {health: ingressclient.Health{Ready: true, Interface: "wg-other", PublicKey: expectedKey}},
		"public key":      {health: ingressclient.Health{Ready: true, Interface: "wg-cyberfield", PublicKey: otherKey}},
	} {
		t.Run(name, func(t *testing.T) {
			err := ensureIngressAgentReady(context.Background(), client, "wg-cyberfield", expectedKey)
			require.Error(t, err)
			require.Equal(t, 1, client.calls)
		})
	}
}

type accessFailureStoreStub struct {
	lease          access.AccessLease
	expected       int64
	revokeRequests int
}

func (*accessFailureStoreStub) CreateAccessLease(context.Context, access.AccessLease) error {
	return nil
}
func (s *accessFailureStoreStub) GetAccessLease(context.Context, string) (access.AccessLease, error) {
	return s.lease, nil
}
func (s *accessFailureStoreStub) UpdateAccessLease(_ context.Context, lease access.AccessLease, expected int64) error {
	s.lease, s.expected = lease, expected
	return nil
}
func (*accessFailureStoreStub) ListAccessLeasesForSandbox(context.Context, string, int64) ([]access.AccessLease, error) {
	return nil, nil
}
func (*accessFailureStoreStub) ListExpiredAccessLeases(context.Context, time.Time, time.Time, string, int) ([]access.AccessLease, error) {
	return nil, nil
}

func (s *accessFailureStoreStub) RequestAccessLeaseRevoke(context.Context, string) (access.AccessLease, error) {
	s.revokeRequests++
	if s.lease.State() != access.AccessRevoking && s.lease.State() != access.AccessRevoked {
		if err := s.lease.BeginRevoke(); err != nil {
			return s.lease, err
		}
	}
	return s.lease, nil
}

func TestFinalizeAccessApplyFailureDurablyRequestsCleanup(t *testing.T) {
	lease, err := access.NewAccessLease("lease-apply", "sandbox-a", "public", "fingerprint", 1, netip.MustParseAddr("10.250.0.2"), netip.MustParsePrefix("10.1.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	store := &accessFailureStoreStub{lease: lease}
	service := &access.Service{Leases: store}

	require.NoError(t, finalizeAccessApplyFailure(context.Background(), service, access.AccessJob{LeaseID: lease.ID()}))
	require.Equal(t, 1, store.revokeRequests)
	require.Equal(t, access.AccessRevoking, store.lease.State())
	require.Zero(t, store.expected, "apply cleanup must use the atomic revoke state-and-intent store")
}

func TestFinalizeAccessRevokeFailureKeepsLeaseRevokingForDurableRetry(t *testing.T) {
	lease, err := access.NewAccessLease("lease-a", "sandbox-a", "public", "fingerprint", 1, netip.MustParseAddr("10.250.0.2"), netip.MustParsePrefix("10.1.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	require.NoError(t, lease.BeginRevoke())
	store := &accessFailureStoreStub{lease: lease}

	require.Error(t, finalizeAccessRevokeFailure(context.Background(), store, access.AccessJob{LeaseID: lease.ID()}))
	require.Equal(t, access.AccessRevoking, store.lease.State())
	require.Zero(t, store.expected, "a failed helper cleanup must not become a terminal lease state")
}

func TestFinalizeAccessRevokeFailureRetriesEvenAfterLeaseIsRevoked(t *testing.T) {
	lease, err := access.NewAccessLease("lease-a", "sandbox-a", "public", "fingerprint", 1, netip.MustParseAddr("10.250.0.2"), netip.MustParsePrefix("10.1.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	require.NoError(t, lease.BeginRevoke())
	require.NoError(t, lease.Revoke())
	store := &accessFailureStoreStub{lease: lease, expected: -1}

	require.Error(t, finalizeAccessRevokeFailure(context.Background(), store, access.AccessJob{LeaseID: lease.ID()}))
	require.EqualValues(t, -1, store.expected)
}

var _ access.AccessLeaseRepository = (*accessFailureStoreStub)(nil)
var _ access.AccessLeaseRevokeStore = (*accessFailureStoreStub)(nil)

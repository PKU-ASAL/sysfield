package ingress

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"sort"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/stretchr/testify/require"
)

type sandboxLookupStub struct{ box core.Sandbox }

func (s sandboxLookupStub) GetSandbox(context.Context, string) (core.Sandbox, error) {
	return s.box, nil
}

type networkLookupStub struct{ lease core.NetworkLease }

func (s networkLookupStub) GetNetworkLease(context.Context, string, int64) (core.NetworkLease, error) {
	return s.lease, nil
}

type revokeHelperStub struct{}

func (revokeHelperStub) Apply(context.Context, ApplyRequest) (Operation, error) {
	return Operation{}, nil
}
func (revokeHelperStub) Observe(context.Context, string) (Operation, error) {
	return Operation{}, nil
}
func (revokeHelperStub) Revoke(_ context.Context, request RevokeRequest) (Operation, error) {
	return Operation{ID: "revoke-" + request.LeaseID, State: OperationApplied}, nil
}

type captureRevokeHelper struct {
	RevokeRequest RevokeRequest
}

func (captureRevokeHelper) Apply(context.Context, ApplyRequest) (Operation, error) {
	return Operation{}, nil
}
func (captureRevokeHelper) Observe(context.Context, string) (Operation, error) {
	return Operation{}, nil
}
func (h *captureRevokeHelper) Revoke(_ context.Context, request RevokeRequest) (Operation, error) {
	h.RevokeRequest = request
	return Operation{ID: "revoke-" + request.LeaseID, State: OperationApplied}, nil
}

type accessRequestStoreStub struct {
	calls  int
	leases []core.AccessLease
}

type accessLeaseRepositoryStub struct {
	active           []core.AccessLease
	sandboxLeases    []core.AccessLease
	activeCursors    []string
	expired          []core.AccessLease
	expiredCursors   []string
	expiredScanTimes []time.Time
	lease            core.AccessLease
	createdVersion   int64
	updates          int
	updateExpected   int64
	revokeRequests   int
	revokeRequestErr error
	revokeFailureIDs map[string]error
}

func (s *accessLeaseRepositoryStub) CreateAccessLease(_ context.Context, lease core.AccessLease) error {
	s.lease = lease
	s.createdVersion = lease.Version()
	return nil
}
func (s *accessLeaseRepositoryStub) GetAccessLease(_ context.Context, id string) (core.AccessLease, error) {
	if s.lease.ID() == id {
		return s.lease, nil
	}
	for _, lease := range s.active {
		if lease.ID() == id {
			return lease, nil
		}
	}
	return core.AccessLease{}, core.ErrNotFound
}
func (s *accessLeaseRepositoryStub) UpdateAccessLease(_ context.Context, lease core.AccessLease, expected int64) error {
	s.updates++
	s.updateExpected = expected
	s.lease = lease
	return nil
}
func (s *accessLeaseRepositoryStub) ListAccessLeasesForSandbox(context.Context, string, int64) ([]core.AccessLease, error) {
	return append([]core.AccessLease(nil), s.sandboxLeases...), nil
}
func (s *accessLeaseRepositoryStub) ListExpiredAccessLeases(_ context.Context, now time.Time, afterExpiresAt time.Time, afterID string, limit int) ([]core.AccessLease, error) {
	s.expiredCursors = append(s.expiredCursors, afterID)
	s.expiredScanTimes = append(s.expiredScanTimes, now)
	expired := append([]core.AccessLease(nil), s.expired...)
	sort.Slice(expired, func(i, j int) bool {
		if expired[i].ExpiresAt().Equal(expired[j].ExpiresAt()) {
			return expired[i].ID() < expired[j].ID()
		}
		return expired[i].ExpiresAt().Before(expired[j].ExpiresAt())
	})
	out := make([]core.AccessLease, 0, limit)
	for _, lease := range expired {
		if lease.ExpiresAt().Before(afterExpiresAt) || (lease.ExpiresAt().Equal(afterExpiresAt) && lease.ID() <= afterID) {
			continue
		}
		out = append(out, lease)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}
func (s *accessLeaseRepositoryStub) ListActiveAccessLeases(_ context.Context, afterID string, limit int) ([]core.AccessLease, error) {
	s.activeCursors = append(s.activeCursors, afterID)
	active := append([]core.AccessLease(nil), s.active...)
	sort.Slice(active, func(i, j int) bool { return active[i].ID() < active[j].ID() })
	out := make([]core.AccessLease, 0, limit)
	for _, lease := range active {
		if lease.ID() <= afterID {
			continue
		}
		out = append(out, lease)
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

func (s *accessLeaseRepositoryStub) RequestAccessLeaseRevoke(_ context.Context, id string) (core.AccessLease, error) {
	s.revokeRequests++
	if err := s.revokeFailureIDs[id]; err != nil {
		return core.AccessLease{}, err
	}
	if s.revokeRequestErr != nil {
		return core.AccessLease{}, s.revokeRequestErr
	}
	lease := s.lease
	if lease.ID() == "" {
		for _, candidate := range s.expired {
			if candidate.ID() == id {
				lease = candidate
				break
			}
		}
	}
	if lease.State() != core.AccessRevoking && lease.State() != core.AccessRevoked {
		if err := lease.BeginRevoke(); err != nil {
			return lease, err
		}
		s.lease = lease
	}
	return lease, nil
}

func TestRevokeAsyncAtomicallyTransitionsLeaseAndWritesIntent(t *testing.T) {
	lease := activeAccessLease(t, "lease-atomic")
	repository := &accessLeaseRepositoryStub{lease: lease}
	service := &Service{Leases: repository}

	got, err := service.RevokeAsync(context.Background(), lease.ID())
	require.NoError(t, err)
	require.Equal(t, core.AccessRevoking, got.State())
	require.Equal(t, 1, repository.revokeRequests)
	require.Zero(t, repository.updates, "lease transition and revoke intent must not be split across repositories")
}

func TestRevokeAsyncRepairsMissingIntentForAlreadyRevokingLease(t *testing.T) {
	lease := activeAccessLease(t, "lease-repair")
	require.NoError(t, lease.BeginRevoke())
	repository := &accessLeaseRepositoryStub{lease: lease}
	service := &Service{Leases: repository}

	got, err := service.RevokeAsync(context.Background(), lease.ID())
	require.NoError(t, err)
	require.Equal(t, core.AccessRevoking, got.State())
	require.Equal(t, 1, repository.revokeRequests)
}

func TestRevokeAsyncRepairsMissingIntentForAlreadyRevokedLease(t *testing.T) {
	lease := activeAccessLease(t, "lease-revoked-repair")
	require.NoError(t, lease.BeginRevoke())
	require.NoError(t, lease.Revoke())
	repository := &accessLeaseRepositoryStub{lease: lease}
	service := &Service{Leases: repository}

	got, err := service.RevokeAsync(context.Background(), lease.ID())
	require.NoError(t, err)
	require.Equal(t, core.AccessRevoked, got.State())
	require.Equal(t, 1, repository.revokeRequests)
}

func TestSynchronousRevokeUsesPersistedLeaseVersion(t *testing.T) {
	lease := activeAccessLease(t, "lease-sync")
	persistedVersion := lease.Version()
	repository := &accessLeaseRepositoryStub{lease: lease}
	service := &Service{Leases: repository, Helper: revokeHelperStub{}}

	got, err := service.Revoke(context.Background(), lease.ID())
	require.NoError(t, err)
	require.Equal(t, core.AccessRevoked, got.State())
	require.Equal(t, persistedVersion, repository.updateExpected)
}

func TestRevokePreservesSharedSandboxCIDRForAnotherLease(t *testing.T) {
	lease := activeAccessLease(t, "lease-shared-a")
	other := activeAccessLease(t, "lease-shared-b")
	repository := &accessLeaseRepositoryStub{lease: lease, sandboxLeases: []core.AccessLease{lease, other}}
	helper := &captureRevokeHelper{}
	service := &Service{Leases: repository, Helper: helper}

	_, err := service.Revoke(context.Background(), lease.ID())
	require.NoError(t, err)
	require.True(t, helper.RevokeRequest.PreserveSandboxCIDR)
}

type createHelperStub struct {
	applyRequest  ApplyRequest
	revokeRequest RevokeRequest
	applyErr      error
	revokeErr     error
	revokeCalls   int
}

func (s *createHelperStub) Apply(_ context.Context, request ApplyRequest) (Operation, error) {
	s.applyRequest = request
	return Operation{ID: "apply-" + request.LeaseID, State: OperationApplied}, s.applyErr
}

func (*createHelperStub) Observe(context.Context, string) (Operation, error) {
	return Operation{}, nil
}

func (s *createHelperStub) Revoke(_ context.Context, request RevokeRequest) (Operation, error) {
	s.revokeCalls++
	s.revokeRequest = request
	return Operation{ID: "revoke-" + request.LeaseID, State: OperationApplied}, s.revokeErr
}

func TestSynchronousCreatePersistsActiveLeaseAgainstOriginalVersion(t *testing.T) {
	box := readySandbox(t, "sandbox-sync-success")
	network := activeNetworkLease(t, box)
	repository := &accessLeaseRepositoryStub{}
	helper := &createHelperStub{}
	service := &Service{
		Sandboxes: sandboxLookupStub{box: box}, Networks: networkLookupStub{lease: network},
		Leases: repository, Helper: helper, GatewayPublicKey: "gateway-public-key", Endpoint: "gateway.example:51820",
	}

	lease, _, _, err := service.Create(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, core.AccessActive, lease.State())
	require.Equal(t, repository.createdVersion, repository.updateExpected)
	require.Equal(t, core.AccessActive, repository.lease.State())
}

func TestSynchronousCreateCleansPartialApplyAndPersistsFailureAgainstOriginalVersion(t *testing.T) {
	box := readySandbox(t, "sandbox-sync-failure")
	network := activeNetworkLease(t, box)
	repository := &accessLeaseRepositoryStub{}
	applyErr := errors.New("apply partially mutated gateway")
	cleanupErr := errors.New("cleanup failed")
	helper := &createHelperStub{applyErr: applyErr, revokeErr: cleanupErr}
	service := &Service{
		Sandboxes: sandboxLookupStub{box: box}, Networks: networkLookupStub{lease: network},
		Leases: repository, Helper: helper, GatewayPublicKey: "gateway-public-key", Endpoint: "gateway.example:51820",
	}

	lease, _, _, err := service.Create(context.Background(), box.ID())
	require.ErrorIs(t, err, applyErr)
	require.ErrorIs(t, err, cleanupErr)
	require.Equal(t, 1, helper.revokeCalls)
	require.Equal(t, helper.applyRequest.LeaseID, helper.revokeRequest.LeaseID)
	require.Equal(t, helper.applyRequest.ClientPublicKey, helper.revokeRequest.ClientPublicKey)
	require.Equal(t, helper.applyRequest.ClientAddress, helper.revokeRequest.ClientAddress)
	require.Equal(t, helper.applyRequest.SandboxCIDR, helper.revokeRequest.SandboxCIDR)
	require.Equal(t, core.AccessFailed, lease.State())
	require.Equal(t, core.AccessFailed, repository.lease.State())
	require.Equal(t, repository.createdVersion, repository.updateExpected)
}

func (s *accessRequestStoreStub) CreateAccessLeaseWithIntent(_ context.Context, lease core.AccessLease, _ core.AccessJob) error {
	s.calls++
	if s.calls == 1 {
		return core.ErrAlreadyExists
	}
	s.leases = append(s.leases, lease)
	return nil
}

func TestCreateAsyncRetriesClientAddressCollisionAtomically(t *testing.T) {
	box := readySandbox(t, "sandbox-a")
	network, err := core.RehydrateNetworkLease(core.NetworkLeaseSnapshot{SandboxID: box.ID(), Generation: box.Generation(), Provider: "sysbox", AddressSpace: netip.MustParsePrefix("10.0.0.0/8"), SubnetCIDR: netip.MustParsePrefix("10.42.0.0/24"), State: core.NetworkLeaseActive, CreatedAt: time.Now().UTC()})
	require.NoError(t, err)
	requests := &accessRequestStoreStub{}
	keys := []KeyPair{
		{PrivateKey: "private-a", PublicKey: "public-a", Fingerprint: "fingerprint-a"},
		{PrivateKey: "private-b", PublicKey: "public-b", Fingerprint: "fingerprint-b"},
	}
	service := &Service{
		Sandboxes:        sandboxLookupStub{box: box},
		Networks:         networkLookupStub{lease: network},
		Requests:         requests,
		GatewayPublicKey: "gateway-public-key",
		Endpoint:         "gateway.example:51820",
		KeyPairs: func() (KeyPair, error) {
			key := keys[0]
			keys = keys[1:]
			return key, nil
		},
	}

	lease, profile, err := service.CreateAsync(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, 2, requests.calls)
	require.Equal(t, "public-b", lease.ClientPublicKey())
	require.Contains(t, profile, "PrivateKey = private-b")
	require.Len(t, requests.leases, 1)
	require.Equal(t, lease.ID(), requests.leases[0].ID())
}

func TestCreateAsyncRequiresAtomicRequestStore(t *testing.T) {
	service := &Service{}
	_, _, err := service.CreateAsync(context.Background(), "sandbox-a")
	require.ErrorIs(t, err, ErrHelperUnavailable)
}

func TestClientAddressNeverUsesGatewayOrBroadcast(t *testing.T) {
	pool := netip.MustParsePrefix("10.250.0.0/24")
	for value := 0; value < 256; value++ {
		var digest [32]byte
		digest[0] = byte(value)
		address := clientAddress(digest, pool)
		require.True(t, address.Is4())
		octets := address.As4()
		require.GreaterOrEqual(t, octets[3], byte(2))
		require.LessOrEqual(t, octets[3], byte(254))
	}
}

func TestClientAddressPreservesDefaultPoolMapping(t *testing.T) {
	var digest [32]byte
	digest[0], digest[1] = 42, 99
	require.Equal(t, netip.MustParseAddr("10.250.0.44"), clientAddress(digest, netip.MustParsePrefix("10.250.0.0/24")))
}

func TestClientAddressUsesConfiguredPoolAcrossSupportedSizes(t *testing.T) {
	for _, raw := range []string{"10.251.0.0/16", "10.251.8.0/24", "10.251.8.0/30"} {
		t.Run(raw, func(t *testing.T) {
			pool := netip.MustParsePrefix(raw)
			for value := 0; value < 256; value++ {
				var digest [32]byte
				digest[0], digest[1] = byte(value), byte(255-value)
				address := clientAddress(digest, pool)
				require.True(t, pool.Contains(address))
				require.NotEqual(t, pool.Addr(), address)
				require.NotEqual(t, pool.Addr().Next(), address, "first host is reserved for the gateway")
				require.NotEqual(t, lastIPv4Address(pool), address)
			}
		})
	}
}

func TestPrepareAsyncCustomRunnerPoolPassesAgentPolicy(t *testing.T) {
	box := readySandbox(t, "sandbox-custom-runner-pool")
	network := activeNetworkLease(t, box)
	pool := netip.MustParsePrefix("10.251.0.0/24")
	service := &Service{
		Sandboxes: sandboxLookupStub{box: box}, Networks: networkLookupStub{lease: network},
		GatewayPublicKey: "gateway-public-key", Endpoint: "gateway.example:51820", RunnerClientPool: pool,
		KeyPairs: func() (KeyPair, error) {
			return KeyPair{PrivateKey: "private", PublicKey: "public", Fingerprint: "fingerprint"}, nil
		},
	}

	lease, _, err := service.PrepareAsync(context.Background(), box.ID())
	require.NoError(t, err)
	require.True(t, pool.Contains(lease.ClientAddress()))
	runner := &recordingCommandRunner{}
	helper := &LinuxHelper{
		Runner: runner, Interface: "wg-cyberfield", GatewayAddress: "10.250.0.1/24",
		RunnerClientPool: pool.String(), SandboxAddressSpace: "10.0.0.0/8", SandboxPrefixBits: 24,
	}
	_, err = helper.Apply(context.Background(), ApplyRequest{
		LeaseID: lease.ID(), SandboxID: lease.SandboxID(), ClientPublicKey: lease.ClientPublicKey(),
		ClientAddress: netip.PrefixFrom(lease.ClientAddress(), 32), SandboxCIDR: lease.SandboxCIDR(),
	})
	require.NoError(t, err)
	require.NotZero(t, runner.calls)
}

func TestReconcileActiveReappliesDatabaseDesiredState(t *testing.T) {
	lease, err := core.NewAccessLease("lease-active", "sandbox-a", "public-key", "fingerprint", 1, netip.MustParseAddr("10.250.0.45"), netip.MustParsePrefix("10.42.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	require.NoError(t, lease.Activate("old-agent-operation"))
	repository := &accessLeaseRepositoryStub{active: []core.AccessLease{lease}}
	helper := NewFakeHelper()
	service := &Service{Leases: repository, Helper: helper}

	count, err := service.ReconcileActive(context.Background(), 100)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	operation, err := helper.Observe(context.Background(), "op-"+lease.ID())
	require.NoError(t, err)
	require.True(t, operation.PeerPresent)
	require.True(t, operation.RulesPresent)
}

type reconcileHelperStub struct {
	applyErrors map[string]error
	revokeError error
	applied     []string
	onApply     func(ApplyRequest)
	revoked     []string
}

func (s *reconcileHelperStub) Apply(_ context.Context, request ApplyRequest) (Operation, error) {
	s.applied = append(s.applied, request.LeaseID)
	if s.onApply != nil {
		s.onApply(request)
	}
	if err := s.applyErrors[request.LeaseID]; err != nil {
		return Operation{}, err
	}
	return Operation{ID: "apply-" + request.LeaseID, State: OperationApplied}, nil
}

func (*reconcileHelperStub) Observe(context.Context, string) (Operation, error) {
	return Operation{}, nil
}

func (s *reconcileHelperStub) Revoke(_ context.Context, request RevokeRequest) (Operation, error) {
	s.revoked = append(s.revoked, request.LeaseID)
	return Operation{ID: "revoke-" + request.LeaseID, State: OperationApplied}, s.revokeError
}

type accessIntentWriterStub struct {
	revoked []string
}

func (*accessIntentWriterStub) PutAccessIntent(context.Context, core.AccessJob) error { return nil }
func (s *accessIntentWriterStub) PutAccessRevokeIntent(_ context.Context, leaseID string) error {
	s.revoked = append(s.revoked, leaseID)
	return nil
}

func TestReconcileActiveCompensatesWhenLeaseIsRevokedDuringApply(t *testing.T) {
	lease := activeAccessLease(t, "lease-revoked-during-reconcile")
	repository := &accessLeaseRepositoryStub{active: []core.AccessLease{lease}, lease: lease}
	helper := &reconcileHelperStub{}
	helper.onApply = func(ApplyRequest) {
		concurrent := repository.lease
		require.NoError(t, concurrent.BeginRevoke())
		require.NoError(t, concurrent.Revoke())
		repository.lease = concurrent
	}
	intents := &accessIntentWriterStub{}
	service := &Service{Leases: repository, Helper: helper, Intents: intents}

	count, err := service.ReconcileActive(context.Background(), 100)

	require.NoError(t, err)
	require.Zero(t, count)
	require.Equal(t, []string{lease.ID()}, helper.applied)
	require.Equal(t, []string{lease.ID()}, helper.revoked)
	require.Equal(t, []string{lease.ID()}, intents.revoked)
}

func TestReconcileActiveDurablyRetriesFailedStaleCompensation(t *testing.T) {
	lease := activeAccessLease(t, "lease-stale-cleanup-retry")
	repository := &accessLeaseRepositoryStub{active: []core.AccessLease{lease}, lease: lease}
	cleanupErr := errors.New("agent temporarily unavailable")
	helper := &reconcileHelperStub{revokeError: cleanupErr}
	helper.onApply = func(ApplyRequest) {
		concurrent := repository.lease
		require.NoError(t, concurrent.BeginRevoke())
		require.NoError(t, concurrent.Revoke())
		repository.lease = concurrent
	}
	intents := &accessIntentWriterStub{}
	service := &Service{Leases: repository, Helper: helper, Intents: intents}

	count, err := service.ReconcileActive(context.Background(), 100)

	require.Zero(t, count)
	require.ErrorIs(t, err, cleanupErr)
	require.Equal(t, []string{lease.ID()}, intents.revoked)
	require.Equal(t, []string{lease.ID()}, helper.revoked)
}

func TestRevokeReconcilesHelperForAlreadyRevokedLease(t *testing.T) {
	lease := activeAccessLease(t, "lease-revoked-helper-cleanup")
	require.NoError(t, lease.BeginRevoke())
	require.NoError(t, lease.Revoke())
	repository := &accessLeaseRepositoryStub{lease: lease}
	helper := &reconcileHelperStub{}
	service := &Service{Leases: repository, Helper: helper}

	got, err := service.Revoke(context.Background(), lease.ID())

	require.NoError(t, err)
	require.Equal(t, core.AccessRevoked, got.State())
	require.Equal(t, []string{lease.ID()}, helper.revoked)
}

func TestReconcileActiveContinuesAfterLeaseApplyFailure(t *testing.T) {
	repository := &accessLeaseRepositoryStub{active: []core.AccessLease{
		activeAccessLease(t, "a-bad"),
		activeAccessLease(t, "b-good"),
	}}
	applyErr := errors.New("gateway rejected peer")
	helper := &reconcileHelperStub{applyErrors: map[string]error{"a-bad": applyErr}}
	service := &Service{Leases: repository, Helper: helper}

	count, err := service.ReconcileActive(context.Background(), 1000)

	require.Equal(t, 1, count)
	require.ErrorIs(t, err, applyErr)
	require.ErrorContains(t, err, "a-bad")
	require.Equal(t, []string{"a-bad", "b-good"}, helper.applied)
}

func TestReconcileActiveTraversesEveryPage(t *testing.T) {
	active := make([]core.AccessLease, 1001)
	for i := range active {
		active[i] = activeAccessLease(t, fmt.Sprintf("lease-%04d", i))
	}
	repository := &accessLeaseRepositoryStub{active: active}
	helper := &reconcileHelperStub{}
	service := &Service{Leases: repository, Helper: helper}

	count, err := service.ReconcileActive(context.Background(), 1000)

	require.NoError(t, err)
	require.Equal(t, 1001, count)
	require.Len(t, helper.applied, 1001)
	require.Equal(t, []string{"", "lease-0999"}, repository.activeCursors)
}

type nonAdvancingAccessLeaseRepository struct {
	*accessLeaseRepositoryStub
	page []core.AccessLease
}

func (s *nonAdvancingAccessLeaseRepository) ListActiveAccessLeases(_ context.Context, afterID string, _ int) ([]core.AccessLease, error) {
	s.activeCursors = append(s.activeCursors, afterID)
	return s.page, nil
}

func TestReconcileActiveRejectsNonAdvancingCursor(t *testing.T) {
	page := []core.AccessLease{
		activeAccessLease(t, "lease-a"),
		activeAccessLease(t, "lease-b"),
	}
	base := &accessLeaseRepositoryStub{active: page}
	repository := &nonAdvancingAccessLeaseRepository{
		accessLeaseRepositoryStub: base,
		page:                      page,
	}
	service := &Service{Leases: repository, Helper: &reconcileHelperStub{}}

	count, err := service.ReconcileActive(context.Background(), 2)

	require.Equal(t, 2, count)
	require.ErrorContains(t, err, "cursor did not advance")
	require.ErrorContains(t, err, "lease-b")
	require.Equal(t, []string{"", "lease-b"}, base.activeCursors)
}

func TestReconcileExpiredContinuesAfterRevokeFailureAndTraversesEveryPage(t *testing.T) {
	expiredAt := time.Now().UTC().Add(-time.Hour)
	leases := make([]core.AccessLease, 101)
	for i := range leases {
		lease := expiredAccessLease(t, fmt.Sprintf("lease-%03d", i), expiredAt)
		leases[i] = lease
	}
	repository := &accessLeaseRepositoryStub{expired: leases}
	revokeErr := errors.New("revoke failed")
	repository.revokeFailureIDs = map[string]error{"lease-000": revokeErr}
	service := &Service{Leases: repository}

	count, err := service.ReconcileExpired(context.Background(), 100)

	require.ErrorIs(t, err, revokeErr)
	require.ErrorContains(t, err, "lease-000")
	require.Equal(t, 100, count)
	require.Equal(t, 101, repository.revokeRequests)
	require.Equal(t, []string{"", "lease-099"}, repository.expiredCursors)
	require.Len(t, repository.expiredScanTimes, 2)
	require.Equal(t, repository.expiredScanTimes[0], repository.expiredScanTimes[1])
}

func TestReconcileExpiredRejectsNonAdvancingCursor(t *testing.T) {
	base := &nonAdvancingExpiredAccessLeaseRepository{accessLeaseRepositoryStub: &accessLeaseRepositoryStub{expired: []core.AccessLease{expiredAccessLease(t, "lease-a", time.Now().UTC().Add(-time.Hour))}}}
	service := &Service{Leases: base}

	count, err := service.ReconcileExpired(context.Background(), 1)

	require.Error(t, err)
	require.Contains(t, err.Error(), "cursor did not advance")
	require.Equal(t, 1, count)
}

type nonAdvancingExpiredAccessLeaseRepository struct {
	*accessLeaseRepositoryStub
}

func (s *nonAdvancingExpiredAccessLeaseRepository) ListExpiredAccessLeases(_ context.Context, _ time.Time, _ time.Time, afterID string, _ int) ([]core.AccessLease, error) {
	s.expiredCursors = append(s.expiredCursors, afterID)
	return s.expired, nil
}

func readySandbox(t *testing.T, id string) core.Sandbox {
	t.Helper()
	handle, err := core.NewProviderHandle(json.RawMessage(`{"topology":"campus"}`))
	require.NoError(t, err)
	now := time.Now().UTC()
	box, err := core.RehydrateSandbox(core.SandboxSnapshot{
		ID: id, RevisionID: "revision-a", Provider: "sysbox", Generation: 1, State: core.SandboxReady,
		ProviderHandle: handle, ProviderInstanceKey: id + "-instance",
		ProviderOperation: core.ProviderOperation{ExternalID: id + "-operation", InstanceKey: id + "-instance", Status: core.OperationSucceeded, Handle: handle},
		Version:           5, CreatedAt: now, UpdatedAt: now,
	})
	require.NoError(t, err)
	return box
}

func activeNetworkLease(t *testing.T, box core.Sandbox) core.NetworkLease {
	t.Helper()
	lease, err := core.RehydrateNetworkLease(core.NetworkLeaseSnapshot{
		SandboxID: box.ID(), Generation: box.Generation(), Provider: "sysbox",
		AddressSpace: netip.MustParsePrefix("10.0.0.0/8"), SubnetCIDR: netip.MustParsePrefix("10.42.0.0/24"),
		State: core.NetworkLeaseActive, CreatedAt: time.Now().UTC(),
	})
	require.NoError(t, err)
	return lease
}

func activeAccessLease(t *testing.T, id string) core.AccessLease {
	t.Helper()
	lease, err := core.NewAccessLease(id, "sandbox-a", "public-"+id, "fingerprint-"+id, 1, netip.MustParseAddr("10.250.0.45"), netip.MustParsePrefix("10.42.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	require.NoError(t, lease.Activate("operation-"+id))
	return lease
}

func expiredAccessLease(t *testing.T, id string, expiresAt time.Time) core.AccessLease {
	t.Helper()
	createdAt := expiresAt.Add(-time.Hour)
	lease, err := core.RehydrateAccessLease(core.AccessLeaseSnapshot{
		ID: id, SandboxID: "sandbox-a", SandboxGeneration: 1,
		ClientPublicKey: "public-" + id, KeyFingerprint: "fingerprint-" + id,
		ClientAddress: netip.MustParseAddr("10.250.0.45"), SandboxCIDR: netip.MustParsePrefix("10.42.0.0/24"),
		State: core.AccessActive, ExpiresAt: expiresAt, HelperOperation: "operation-" + id,
		CreatedAt: createdAt, UpdatedAt: createdAt,
	})
	require.NoError(t, err)
	return lease
}

var _ core.AccessLeaseRequestStore = (*accessRequestStoreStub)(nil)
var _ core.AccessLeaseRepository = (*accessLeaseRepositoryStub)(nil)
var _ core.ActiveAccessLeaseRepository = (*accessLeaseRepositoryStub)(nil)

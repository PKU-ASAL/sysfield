package access

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

type SandboxLookup interface {
	GetSandbox(context.Context, string) (sandbox.Sandbox, error)
}
type NetworkLookup interface {
	GetNetworkLease(context.Context, string, int64) (sandbox.NetworkLease, error)
}
type Service struct {
	Sandboxes                  SandboxLookup
	Networks                   NetworkLookup
	Leases                     AccessLeaseRepository
	Requests                   AccessLeaseRequestStore
	Helper                     Helper
	GatewayPublicKey, Endpoint string
	RunnerClientPool           netip.Prefix
	TTL                        time.Duration
	Intents                    AccessIntentWriter
	KeyPairs                   func() (KeyPair, error)
}

func (s *Service) GetAccessLease(ctx context.Context, id string) (AccessLease, error) {
	if s.Leases == nil {
		return AccessLease{}, ErrHelperUnavailable
	}
	return s.Leases.GetAccessLease(ctx, id)
}

func (s *Service) CreateAsync(ctx context.Context, sandboxID string) (AccessLease, string, error) {
	if s.Sandboxes == nil || s.Networks == nil || s.Requests == nil {
		return AccessLease{}, "", ErrHelperUnavailable
	}
	for attempt := 0; attempt < 64; attempt++ {
		lease, profile, createErr := s.PrepareAsync(ctx, sandboxID)
		if createErr != nil {
			return AccessLease{}, "", createErr
		}
		job := AccessJob{LeaseID: lease.ID(), SandboxID: lease.SandboxID(), Generation: lease.SandboxGeneration()}
		if createErr = s.Requests.CreateAccessLeaseWithIntent(ctx, lease, job); createErr == nil {
			return lease, profile, nil
		}
		if !errors.Is(createErr, sandbox.ErrAlreadyExists) {
			return AccessLease{}, "", createErr
		}
	}
	return AccessLease{}, "", sandbox.ErrConflict
}

func (s *Service) PrepareAsync(ctx context.Context, sandboxID string) (AccessLease, string, error) {
	if s.Sandboxes == nil || s.Networks == nil {
		return AccessLease{}, "", ErrHelperUnavailable
	}
	box, err := s.Sandboxes.GetSandbox(ctx, sandboxID)
	if err != nil {
		return AccessLease{}, "", err
	}
	if box.State() != sandbox.SandboxReady {
		return AccessLease{}, "", sandbox.ErrInvalidTransition
	}
	netLease, err := s.Networks.GetNetworkLease(ctx, box.ID(), box.Generation())
	if err != nil {
		return AccessLease{}, "", err
	}
	keyPairs := s.KeyPairs
	if keyPairs == nil {
		keyPairs = GenerateKeyPair
	}
	kp, err := keyPairs()
	if err != nil {
		return AccessLease{}, "", err
	}
	return s.buildLeaseProfile(box, netLease, kp)
}

func (s *Service) buildLeaseProfile(box sandbox.Sandbox, network sandbox.NetworkLease, kp KeyPair) (AccessLease, string, error) {
	digest := sha256.Sum256([]byte(kp.PublicKey))
	addr := clientAddress(digest, s.runnerClientPool())
	ttl := s.TTL
	if ttl <= 0 {
		ttl = time.Hour
	}
	lease, err := NewAccessLease(fmt.Sprintf("al-%x", digest[:8]), box.ID(), kp.PublicKey, kp.Fingerprint, box.Generation(), addr, network.Snapshot().SubnetCIDR, time.Now().UTC().Add(ttl))
	if err != nil {
		return AccessLease{}, "", err
	}
	if err = lease.BeginConfigure(); err != nil {
		return AccessLease{}, "", err
	}
	profile, err := RenderProfile(ProfileInput{PrivateKey: kp.PrivateKey, GatewayPublicKey: s.GatewayPublicKey, Endpoint: s.Endpoint, ClientAddress: addr, SandboxCIDR: lease.SandboxCIDR(), ExpiresAt: lease.ExpiresAt().Format(time.RFC3339)})
	return lease, profile, err
}

func (s *Service) runnerClientPool() netip.Prefix {
	if s.RunnerClientPool.IsValid() {
		return s.RunnerClientPool
	}
	return netip.MustParsePrefix("10.250.0.0/24")
}

func clientAddress(digest [32]byte, pool netip.Prefix) netip.Addr {
	baseBytes := pool.Masked().Addr().As4()
	base := binary.BigEndian.Uint32(baseBytes[:])
	addressCount := uint64(1) << uint(32-pool.Bits())
	hash := binary.BigEndian.Uint64(digest[:8])
	if pool.Bits() == 24 {
		hash = uint64(digest[0])
	}
	offset := uint32(2 + hash%(addressCount-3))
	value := base + offset
	return netip.AddrFrom4([4]byte{byte(value >> 24), byte(value >> 16), byte(value >> 8), byte(value)})
}

func (s *Service) Create(ctx context.Context, sandboxID string) (AccessLease, KeyPair, string, error) {
	box, err := s.Sandboxes.GetSandbox(ctx, sandboxID)
	if err != nil {
		return AccessLease{}, KeyPair{}, "", err
	}
	if box.State() != sandbox.SandboxReady {
		return AccessLease{}, KeyPair{}, "", sandbox.ErrInvalidTransition
	}
	netLease, err := s.Networks.GetNetworkLease(ctx, box.ID(), box.Generation())
	if err != nil {
		return AccessLease{}, KeyPair{}, "", err
	}
	kp, err := GenerateKeyPair()
	if err != nil {
		return AccessLease{}, KeyPair{}, "", err
	}
	digest := sha256.Sum256([]byte(kp.PublicKey))
	addr := clientAddress(digest, s.runnerClientPool())
	id := fmt.Sprintf("al-%x", digest[:8])
	ttl := s.TTL
	if ttl <= 0 {
		ttl = time.Hour
	}
	lease, err := NewAccessLease(id, box.ID(), kp.PublicKey, kp.Fingerprint, box.Generation(), addr, netLease.Snapshot().SubnetCIDR, time.Now().UTC().Add(ttl))
	if err != nil {
		return AccessLease{}, KeyPair{}, "", err
	}
	expected := lease.Version()
	if err = s.Leases.CreateAccessLease(ctx, lease); err != nil {
		return AccessLease{}, KeyPair{}, "", err
	}
	if err = lease.BeginConfigure(); err != nil {
		return AccessLease{}, KeyPair{}, "", err
	}
	applyRequest := ApplyRequest{LeaseID: lease.ID(), SandboxID: box.ID(), ClientPublicKey: kp.PublicKey, ClientAddress: netip.PrefixFrom(addr, 32), SandboxCIDR: lease.SandboxCIDR(), ExpiresAt: lease.ExpiresAt().Format(time.RFC3339)}
	op, err := s.Helper.Apply(ctx, applyRequest)
	if err != nil {
		_, cleanupErr := s.Helper.Revoke(ctx, RevokeRequest{
			LeaseID: lease.ID(), ClientPublicKey: kp.PublicKey,
			ClientAddress: applyRequest.ClientAddress, SandboxCIDR: applyRequest.SandboxCIDR,
		})
		failErr := lease.Fail()
		persistErr := s.Leases.UpdateAccessLease(ctx, lease, expected)
		return lease, kp, "", errors.Join(err, cleanupErr, failErr, persistErr)
	}
	if err = lease.Activate(op.ID); err != nil {
		return lease, kp, "", err
	}
	if err = s.Leases.UpdateAccessLease(ctx, lease, expected); err != nil {
		return lease, kp, "", err
	}
	profile, err := RenderProfile(ProfileInput{PrivateKey: kp.PrivateKey, GatewayPublicKey: s.GatewayPublicKey, Endpoint: s.Endpoint, ClientAddress: addr, SandboxCIDR: lease.SandboxCIDR(), ExpiresAt: lease.ExpiresAt().Format(time.RFC3339)})
	return lease, kp, profile, err
}
func (s *Service) Revoke(ctx context.Context, id string) (AccessLease, error) {
	lease, err := s.Leases.GetAccessLease(ctx, id)
	if err != nil {
		return lease, err
	}
	if lease.State() == AccessRevoked {
		request, requestErr := s.revokeRequest(ctx, lease)
		if requestErr != nil {
			return lease, requestErr
		}
		_, err = s.Helper.Revoke(ctx, request)
		return lease, err
	}
	expected := lease.Version()
	if lease.State() != AccessRevoking {
		if err = lease.BeginRevoke(); err != nil {
			return lease, err
		}
	}
	request, requestErr := s.revokeRequest(ctx, lease)
	if requestErr != nil {
		return lease, requestErr
	}
	if _, err = s.Helper.Revoke(ctx, request); err != nil {
		return lease, err
	}
	if err = lease.Revoke(); err != nil {
		return lease, err
	}
	err = s.Leases.UpdateAccessLease(ctx, lease, expected)
	return lease, err
}

func (s *Service) RevokeSandboxAccess(ctx context.Context, sandboxID string, generation int64) error {
	if s.Leases == nil {
		return ErrHelperUnavailable
	}
	leases, err := s.Leases.ListAccessLeasesForSandbox(ctx, sandboxID, generation)
	if err != nil {
		return err
	}
	for _, lease := range leases {
		switch lease.State() {
		case AccessActive, AccessConfiguring, AccessRevoking:
			if _, err := s.Revoke(ctx, lease.ID()); err != nil {
				return err
			}
		}
	}
	return nil
}

// RevokeSandboxAccessAsync records durable revoke intents for every live lease
// owned by a Sandbox. The River access worker performs the privileged helper
// calls after the Competition lifecycle transaction has committed.
func (s *Service) RevokeSandboxAccessAsync(ctx context.Context, sandboxID string, generation int64) error {
	if s.Leases == nil {
		return ErrHelperUnavailable
	}
	leases, err := s.Leases.ListAccessLeasesForSandbox(ctx, sandboxID, generation)
	if err != nil {
		return err
	}
	for _, lease := range leases {
		switch lease.State() {
		case AccessActive, AccessConfiguring, AccessRevoking:
			if _, err := s.RevokeAsync(ctx, lease.ID()); err != nil && !errors.Is(err, sandbox.ErrConflict) {
				return err
			}
		}
	}
	return nil
}

func (s *Service) revokeRequest(ctx context.Context, lease AccessLease) (RevokeRequest, error) {
	request := RevokeRequest{
		LeaseID: lease.ID(), ClientPublicKey: lease.ClientPublicKey(),
		ClientAddress: netip.PrefixFrom(lease.ClientAddress(), 32), SandboxCIDR: lease.SandboxCIDR(),
	}
	others, err := s.Leases.ListAccessLeasesForSandbox(ctx, lease.SandboxID(), lease.SandboxGeneration())
	if err != nil {
		return RevokeRequest{}, err
	}
	for _, other := range others {
		if other.ID() != lease.ID() && other.State() != AccessRevoked && other.SandboxCIDR() == lease.SandboxCIDR() {
			request.PreserveSandboxCIDR = true
			break
		}
	}
	return request, nil
}

func (s *Service) RevokeAsync(ctx context.Context, id string) (AccessLease, error) {
	store, ok := s.Leases.(AccessLeaseRevokeStore)
	if !ok {
		return AccessLease{}, ErrHelperUnavailable
	}
	return store.RequestAccessLeaseRevoke(ctx, id)
}

func (s *Service) ApplyLease(ctx context.Context, id string) error {
	lease, err := s.Leases.GetAccessLease(ctx, id)
	if err != nil {
		return err
	}
	if lease.State() == AccessActive {
		return nil
	}
	if lease.State() != AccessConfiguring {
		return sandbox.ErrInvalidTransition
	}
	op, err := s.Helper.Apply(ctx, ApplyRequest{LeaseID: lease.ID(), SandboxID: lease.SandboxID(), ClientPublicKey: lease.ClientPublicKey(), ClientAddress: netip.PrefixFrom(lease.ClientAddress(), 32), SandboxCIDR: lease.SandboxCIDR(), ExpiresAt: lease.ExpiresAt().Format(time.RFC3339)})
	if err != nil {
		_ = lease.Fail()
		return err
	}
	if err = lease.Activate(op.ID); err != nil {
		return err
	}
	return s.Leases.UpdateAccessLease(ctx, lease, lease.Version()-1)
}

func (s *Service) ReconcileExpired(ctx context.Context, limit int) (int, error) {
	if limit < 1 {
		limit = 100
	}
	now := time.Now().UTC()
	afterExpiresAt := time.Time{}
	afterID := ""
	count := 0
	var reconcileErrors []error
	for {
		leases, err := s.Leases.ListExpiredAccessLeases(ctx, now, afterExpiresAt, afterID, limit)
		if err != nil {
			reconcileErrors = append(reconcileErrors, err)
			return count, errors.Join(reconcileErrors...)
		}
		if len(leases) == 0 {
			return count, errors.Join(reconcileErrors...)
		}

		last := leases[len(leases)-1]
		nextExpiresAt, nextID := last.ExpiresAt(), last.ID()
		if nextExpiresAt.Before(afterExpiresAt) || (nextExpiresAt.Equal(afterExpiresAt) && nextID <= afterID) {
			reconcileErrors = append(reconcileErrors, fmt.Errorf("expired access lease cursor did not advance: after (%s,%q), got (%s,%q)", afterExpiresAt.Format(time.RFC3339Nano), afterID, nextExpiresAt.Format(time.RFC3339Nano), nextID))
			return count, errors.Join(reconcileErrors...)
		}

		for _, lease := range leases {
			if _, err = s.RevokeAsync(ctx, lease.ID()); err != nil {
				if errors.Is(err, sandbox.ErrConflict) {
					continue
				}
				reconcileErrors = append(reconcileErrors, fmt.Errorf("reconcile expired access lease %q: %w", lease.ID(), err))
				continue
			}
			count++
		}
		if len(leases) < limit {
			return count, errors.Join(reconcileErrors...)
		}
		afterExpiresAt, afterID = nextExpiresAt, nextID
	}
}

func (s *Service) ReconcileActive(ctx context.Context, limit int) (int, error) {
	repository, ok := s.Leases.(ActiveAccessLeaseRepository)
	if !ok || s.Helper == nil {
		return 0, ErrHelperUnavailable
	}
	if limit < 1 {
		limit = 100
	}

	afterID := ""
	count := 0
	var reconcileErrors []error
	for {
		leases, err := repository.ListActiveAccessLeases(ctx, afterID, limit)
		if err != nil {
			reconcileErrors = append(reconcileErrors, err)
			return count, errors.Join(reconcileErrors...)
		}
		if len(leases) == 0 {
			return count, errors.Join(reconcileErrors...)
		}

		nextCursor := leases[len(leases)-1].ID()
		if nextCursor <= afterID {
			reconcileErrors = append(reconcileErrors, fmt.Errorf("active access lease cursor did not advance: after %q, got %q", afterID, nextCursor))
			return count, errors.Join(reconcileErrors...)
		}

		for _, lease := range leases {
			current, getErr := s.Leases.GetAccessLease(ctx, lease.ID())
			if getErr != nil {
				reconcileErrors = append(reconcileErrors, fmt.Errorf("fence active access lease %q before apply: %w", lease.ID(), getErr))
				continue
			}
			if !sameActiveLeaseVersion(current, lease) {
				continue
			}

			applyRequest := ApplyRequest{
				LeaseID: current.ID(), SandboxID: current.SandboxID(), ClientPublicKey: current.ClientPublicKey(),
				ClientAddress: netip.PrefixFrom(current.ClientAddress(), 32), SandboxCIDR: current.SandboxCIDR(), ExpiresAt: current.ExpiresAt().Format(time.RFC3339),
			}
			_, applyErr := s.Helper.Apply(ctx, applyRequest)
			confirmed, confirmErr := s.Leases.GetAccessLease(ctx, lease.ID())
			stale := confirmErr != nil || !sameActiveLeaseVersion(confirmed, current)
			var retryErr error
			var cleanupErr error
			if stale {
				if s.Intents == nil {
					retryErr = ErrHelperUnavailable
				} else {
					retryErr = s.Intents.PutAccessRevokeIntent(ctx, lease.ID())
				}
				request, requestErr := s.revokeRequest(ctx, current)
				if requestErr != nil {
					cleanupErr = requestErr
				} else {
					_, cleanupErr = s.Helper.Revoke(ctx, request)
				}
			}
			if applyErr != nil || confirmErr != nil || retryErr != nil || cleanupErr != nil {
				reconcileErrors = append(reconcileErrors, fmt.Errorf("reconcile active access lease %q: %w", lease.ID(), errors.Join(applyErr, confirmErr, retryErr, cleanupErr)))
			}
			if applyErr != nil || stale {
				continue
			}
			count++
		}
		if len(leases) < limit {
			return count, errors.Join(reconcileErrors...)
		}
		afterID = nextCursor
	}
}

func sameActiveLeaseVersion(current, expected AccessLease) bool {
	return current.ID() == expected.ID() && current.State() == AccessActive && current.Version() == expected.Version()
}

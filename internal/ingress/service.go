package ingress

import (
	"context"
	"crypto/sha256"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/core"
	"net/netip"
	"time"
)

type SandboxLookup interface {
	GetSandbox(context.Context, string) (core.Sandbox, error)
}
type NetworkLookup interface {
	GetNetworkLease(context.Context, string, int64) (core.NetworkLease, error)
}
type Service struct {
	Sandboxes                  SandboxLookup
	Networks                   NetworkLookup
	Leases                     core.AccessLeaseRepository
	Helper                     Helper
	GatewayPublicKey, Endpoint string
	TTL                        time.Duration
	Intents                    core.AccessIntentWriter
}

func (s *Service) CreateAsync(ctx context.Context, sandboxID string) (core.AccessLease, string, error) {
	box, err := s.Sandboxes.GetSandbox(ctx, sandboxID)
	if err != nil {
		return core.AccessLease{}, "", err
	}
	if box.State() != core.SandboxReady {
		return core.AccessLease{}, "", core.ErrInvalidTransition
	}
	netLease, err := s.Networks.GetNetworkLease(ctx, box.ID(), box.Generation())
	if err != nil {
		return core.AccessLease{}, "", err
	}
	kp, err := GenerateKeyPair()
	if err != nil {
		return core.AccessLease{}, "", err
	}
	digest := sha256.Sum256([]byte(kp.PublicKey))
	octet := uint8(digest[0])
	if octet < 2 {
		octet += 2
	}
	addr := netip.MustParseAddr(fmt.Sprintf("10.250.0.%d", octet))
	id := fmt.Sprintf("al-%x", digest[:8])
	ttl := s.TTL
	if ttl <= 0 {
		ttl = time.Hour
	}
	lease, err := core.NewAccessLease(id, box.ID(), kp.PublicKey, kp.Fingerprint, box.Generation(), addr, netLease.Snapshot().SubnetCIDR, time.Now().UTC().Add(ttl))
	if err != nil {
		return core.AccessLease{}, "", err
	}
	if err = lease.BeginConfigure(); err != nil {
		return core.AccessLease{}, "", err
	}
	if err = s.Leases.CreateAccessLease(ctx, lease); err != nil {
		return core.AccessLease{}, "", err
	}
	profile, err := RenderProfile(ProfileInput{PrivateKey: kp.PrivateKey, GatewayPublicKey: s.GatewayPublicKey, Endpoint: s.Endpoint, ClientAddress: addr, SandboxCIDR: lease.SandboxCIDR(), ExpiresAt: lease.ExpiresAt().Format(time.RFC3339)})
	if err != nil {
		return core.AccessLease{}, "", err
	}
	return lease, profile, s.Intents.PutAccessIntent(ctx, core.AccessJob{LeaseID: lease.ID(), SandboxID: box.ID(), Generation: box.Generation()})
}

func (s *Service) Create(ctx context.Context, sandboxID string) (core.AccessLease, KeyPair, string, error) {
	box, err := s.Sandboxes.GetSandbox(ctx, sandboxID)
	if err != nil {
		return core.AccessLease{}, KeyPair{}, "", err
	}
	if box.State() != core.SandboxReady {
		return core.AccessLease{}, KeyPair{}, "", core.ErrInvalidTransition
	}
	netLease, err := s.Networks.GetNetworkLease(ctx, box.ID(), box.Generation())
	if err != nil {
		return core.AccessLease{}, KeyPair{}, "", err
	}
	kp, err := GenerateKeyPair()
	if err != nil {
		return core.AccessLease{}, KeyPair{}, "", err
	}
	digest := sha256.Sum256([]byte(kp.PublicKey))
	octet := uint8(digest[0])
	if octet < 2 {
		octet += 2
	}
	addr := netip.MustParseAddr(fmt.Sprintf("10.250.0.%d", octet))
	id := fmt.Sprintf("al-%x", digest[:8])
	ttl := s.TTL
	if ttl <= 0 {
		ttl = time.Hour
	}
	lease, err := core.NewAccessLease(id, box.ID(), kp.PublicKey, kp.Fingerprint, box.Generation(), addr, netLease.Snapshot().SubnetCIDR, time.Now().UTC().Add(ttl))
	if err != nil {
		return core.AccessLease{}, KeyPair{}, "", err
	}
	if err = s.Leases.CreateAccessLease(ctx, lease); err != nil {
		return core.AccessLease{}, KeyPair{}, "", err
	}
	if err = lease.BeginConfigure(); err != nil {
		return core.AccessLease{}, KeyPair{}, "", err
	}
	op, err := s.Helper.Apply(ctx, ApplyRequest{LeaseID: lease.ID(), SandboxID: box.ID(), ClientPublicKey: kp.PublicKey, ClientAddress: netip.PrefixFrom(addr, 32), SandboxCIDR: lease.SandboxCIDR(), ExpiresAt: lease.ExpiresAt().Format(time.RFC3339)})
	if err != nil {
		_ = lease.Fail()
		return lease, kp, "", err
	}
	if err = lease.Activate(op.ID); err != nil {
		return lease, kp, "", err
	}
	if err = s.Leases.UpdateAccessLease(ctx, lease, lease.Version()-1); err != nil {
		return lease, kp, "", err
	}
	profile, err := RenderProfile(ProfileInput{PrivateKey: kp.PrivateKey, GatewayPublicKey: s.GatewayPublicKey, Endpoint: s.Endpoint, ClientAddress: addr, SandboxCIDR: lease.SandboxCIDR(), ExpiresAt: lease.ExpiresAt().Format(time.RFC3339)})
	return lease, kp, profile, err
}
func (s *Service) Revoke(ctx context.Context, id string) (core.AccessLease, error) {
	lease, err := s.Leases.GetAccessLease(ctx, id)
	if err != nil {
		return lease, err
	}
	if lease.State() == core.AccessRevoked {
		return lease, nil
	}
	if err = lease.BeginRevoke(); err != nil {
		return lease, err
	}
	if _, err = s.Helper.Revoke(ctx, lease.ID(), lease.ClientPublicKey()); err != nil {
		return lease, err
	}
	if err = lease.Revoke(); err != nil {
		return lease, err
	}
	err = s.Leases.UpdateAccessLease(ctx, lease, lease.Version()-1)
	return lease, err
}

func (s *Service) RevokeAsync(ctx context.Context, id string) (core.AccessLease, error) {
	lease, err := s.Leases.GetAccessLease(ctx, id)
	if err != nil {
		return lease, err
	}
	if lease.State() == core.AccessRevoked {
		return lease, nil
	}
	if err = lease.BeginRevoke(); err != nil {
		return lease, err
	}
	if err = s.Leases.UpdateAccessLease(ctx, lease, lease.Version()-1); err != nil {
		return lease, err
	}
	if s.Intents == nil {
		return lease, nil
	}
	if err = s.Intents.PutAccessRevokeIntent(ctx, lease.ID()); err != nil {
		return lease, err
	}
	return lease, nil
}

func (s *Service) ApplyLease(ctx context.Context, id string) error {
	lease, err := s.Leases.GetAccessLease(ctx, id)
	if err != nil {
		return err
	}
	if lease.State() == core.AccessActive {
		return nil
	}
	if lease.State() != core.AccessConfiguring {
		return core.ErrInvalidTransition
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
	leases, err := s.Leases.ListExpiredAccessLeases(ctx, time.Now().UTC(), limit)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, lease := range leases {
		if _, err := s.Revoke(ctx, lease.ID()); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

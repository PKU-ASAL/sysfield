package access

import (
	"errors"
	"net/netip"
	"time"
)

var ErrInvalidAccessLease = errors.New("invalid access lease")

type AccessLeaseState string

const (
	AccessRequested   AccessLeaseState = "requested"
	AccessConfiguring AccessLeaseState = "configuring"
	AccessActive      AccessLeaseState = "active"
	AccessRevoking    AccessLeaseState = "revoking"
	AccessRevoked     AccessLeaseState = "revoked"
	AccessFailed      AccessLeaseState = "failed"
)

type AccessLease struct{ snapshot AccessLeaseSnapshot }

func NewAccessLease(id, sandboxID, publicKey, fingerprint string, generation int64, clientAddress netip.Addr, sandboxCIDR netip.Prefix, expiresAt time.Time) (AccessLease, error) {
	now := time.Now().UTC()
	return RehydrateAccessLease(AccessLeaseSnapshot{ID: id, SandboxID: sandboxID, SandboxGeneration: generation, ClientPublicKey: publicKey, KeyFingerprint: fingerprint, ClientAddress: clientAddress, SandboxCIDR: sandboxCIDR, State: AccessRequested, ExpiresAt: expiresAt, CreatedAt: now, UpdatedAt: now})
}

type AccessLeaseSnapshot struct {
	ID                string
	SandboxID         string
	SandboxGeneration int64
	ClientPublicKey   string
	KeyFingerprint    string
	ClientAddress     netip.Addr
	SandboxCIDR       netip.Prefix
	State             AccessLeaseState
	ExpiresAt         time.Time
	RevokedAt         *time.Time
	HelperOperation   string
	Version           int64
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

func RehydrateAccessLease(s AccessLeaseSnapshot) (AccessLease, error) {
	if s.ID == "" || s.SandboxID == "" || s.SandboxGeneration < 1 || s.ClientPublicKey == "" || s.KeyFingerprint == "" || !s.ClientAddress.IsValid() || !s.SandboxCIDR.IsValid() || s.ExpiresAt.IsZero() || s.Version < 0 || s.CreatedAt.IsZero() || s.UpdatedAt.IsZero() {
		return AccessLease{}, ErrInvalidAccessLease
	}
	if s.ExpiresAt.Before(s.CreatedAt) {
		return AccessLease{}, ErrInvalidAccessLease
	}
	switch s.State {
	case AccessRequested, AccessConfiguring, AccessActive, AccessRevoking, AccessRevoked, AccessFailed:
	default:
		return AccessLease{}, ErrInvalidAccessLease
	}
	return AccessLease{snapshot: s}, nil
}
func (l AccessLease) Snapshot() AccessLeaseSnapshot { return l.snapshot }
func (l AccessLease) ID() string                    { return l.snapshot.ID }
func (l AccessLease) SandboxID() string             { return l.snapshot.SandboxID }
func (l AccessLease) SandboxGeneration() int64      { return l.snapshot.SandboxGeneration }
func (l AccessLease) State() AccessLeaseState       { return l.snapshot.State }
func (l AccessLease) Version() int64                { return l.snapshot.Version }
func (l AccessLease) ExpiresAt() time.Time          { return l.snapshot.ExpiresAt }
func (l AccessLease) ClientPublicKey() string       { return l.snapshot.ClientPublicKey }
func (l AccessLease) ClientAddress() netip.Addr     { return l.snapshot.ClientAddress }
func (l AccessLease) SandboxCIDR() netip.Prefix     { return l.snapshot.SandboxCIDR }
func (l AccessLease) HelperOperation() string       { return l.snapshot.HelperOperation }
func (l *AccessLease) transition(state AccessLeaseState) {
	l.snapshot.State = state
	l.snapshot.Version++
	l.snapshot.UpdatedAt = time.Now().UTC()
}
func (l *AccessLease) BeginConfigure() error {
	if l.snapshot.State != AccessRequested {
		return ErrInvalidTransition
	}
	l.transition(AccessConfiguring)
	return nil
}
func (l *AccessLease) Activate(operation string) error {
	if l.snapshot.State != AccessConfiguring {
		return ErrInvalidTransition
	}
	l.snapshot.HelperOperation = operation
	l.transition(AccessActive)
	return nil
}
func (l *AccessLease) BeginRevoke() error {
	if l.snapshot.State == AccessRevoked {
		return nil
	}
	if l.snapshot.State != AccessActive && l.snapshot.State != AccessFailed && l.snapshot.State != AccessConfiguring {
		return ErrInvalidTransition
	}
	l.transition(AccessRevoking)
	return nil
}
func (l *AccessLease) Revoke() error {
	if l.snapshot.State == AccessRevoked {
		return nil
	}
	if l.snapshot.State != AccessRevoking {
		return ErrInvalidTransition
	}
	l.transition(AccessRevoked)
	now := time.Now().UTC()
	l.snapshot.RevokedAt = &now
	return nil
}
func (l *AccessLease) Fail() error {
	if l.snapshot.State != AccessConfiguring && l.snapshot.State != AccessRevoking {
		return ErrInvalidTransition
	}
	l.transition(AccessFailed)
	return nil
}

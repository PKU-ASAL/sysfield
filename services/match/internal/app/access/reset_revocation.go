package access

import (
	"context"
	"fmt"

	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
)

// PendingResetRevocations is a scoped, unbounded query for exactly one
// assignment. The periodic global retry's LIMIT 100 cannot prove that a
// particular assignment has no unconfirmed data-plane peers.
type PendingResetRevocations interface {
	PendingDeregistrationForAssignment(context.Context, string) ([]coreaccess.AccessLease, error)
}

// RevokeForReset is stronger than the idempotent RevokeAccess: on retry
// it also confirms peers whose leases were marked revoked before a failed
// data-plane deletion. A reset must not publish a new generation until this
// barrier succeeds.
func (u *UseCase) RevokeForReset(ctx context.Context, assignmentID string) error {
	return u.coordinator.Run(ctx, assignmentID, func(inner context.Context) error { return u.WithinScope().RevokeForReset(inner, assignmentID) })
}
func (inner ScopedMutations) RevokeForReset(ctx context.Context, assignmentID string) error {
	u := inner.u
	reader, ok := u.leases.(PendingResetRevocations)
	if !ok {
		return fmt.Errorf("access: reset requires scoped pending-revocation support")
	}
	// A peer of a generation an administrator has acknowledged as stranded on a worker that cannot be reached
	// cannot be confirmed deleted, and waiting for it would hold the reset forever. It stays revoked and
	// unconfirmed, its address stays reserved, and the periodic sweep keeps retrying it; the reset just does not
	// wait for it. Stores that keep no such record confirm every peer, as before.
	revoke := u.leases.RevokeLease
	if scoped, ok := u.leases.(interface {
		RevokeLeaseForReset(context.Context, string) ([]string, error)
	}); ok {
		revoke = scoped.RevokeLeaseForReset
	}
	if err := u.revokeWith(ctx, assignmentID, revoke); err != nil {
		return err
	}
	pending, err := reader.PendingDeregistrationForAssignment(ctx, assignmentID)
	if err != nil {
		return fmt.Errorf("access: inspect reset revocations: %w", err)
	}
	for _, lease := range pending {
		if lease.AssignmentID != assignmentID || lease.PeerID == "" {
			return fmt.Errorf("access: invalid reset revocation inventory")
		}
		if err := u.deregisterPeer(ctx, lease.PeerID); err != nil {
			return fmt.Errorf("access: reset peer deregistration: %w", err)
		}
		if err := u.leases.MarkDeregistered(ctx, []string{lease.PeerID}); err != nil {
			return fmt.Errorf("access: confirm reset peer deregistration: %w", err)
		}
	}
	return nil
}

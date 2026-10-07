package access

import (
	"context"
	"fmt"

	coreaccess "github.com/pku-asal/cyberfield/internal/core/access"
)

// PendingResetRevocations is a scoped, unbounded query for exactly one
// assignment. The periodic global retry's LIMIT 100 cannot prove that a
// particular assignment has no unconfirmed data-plane peers.
type PendingResetRevocations interface {
	PendingDeregistrationForAssignment(context.Context, string) ([]coreaccess.AccessLease, error)
}

// RevokeForReset is stronger than the legacy idempotent RevokeAccess: on retry
// it also confirms peers whose leases were marked revoked before a failed
// data-plane deletion. A reset must not publish a new generation until this
// barrier succeeds. Default Docker reset does not call this optional method.
func (u *UseCase) RevokeForReset(ctx context.Context, assignmentID string) error {
	if u.coordinator != nil {
		return u.coordinator.Run(ctx, assignmentID, func(inner context.Context) error { return u.WithinScope().RevokeForReset(inner, assignmentID) })
	}
	return u.WithinScope().RevokeForReset(ctx, assignmentID)
}
func (inner ScopedMutations) RevokeForReset(ctx context.Context, assignmentID string) error {
	u := inner.u
	unlock := u.lockMutation()
	defer unlock()
	reader, ok := u.leases.(PendingResetRevocations)
	if !ok {
		return fmt.Errorf("access: reset requires scoped pending-revocation support")
	}
	if err := u.revokeAccess(ctx, assignmentID); err != nil {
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
		if err := u.dataplane.DeregisterPeer(ctx, lease.PeerID); err != nil {
			return fmt.Errorf("access: reset peer deregistration: %w", err)
		}
		if err := u.leases.MarkDeregistered(ctx, []string{lease.PeerID}); err != nil {
			return fmt.Errorf("access: confirm reset peer deregistration: %w", err)
		}
	}
	return nil
}

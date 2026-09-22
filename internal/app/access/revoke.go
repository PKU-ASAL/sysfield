package access

import (
	"context"
	"fmt"
	"time"
)

// RevokeAccess marks the team's lease revoked and deregisters its peer from the
// data plane. It is idempotent by construction: the lease store treats a revoke
// of an already-revoked or absent lease as a no-op (returning no peer), and the
// data plane's deregister treats an absent peer as success. The use case does
// no readiness or window checking here — revoking a credential is always
// allowed, because the alternative (a credential that cannot be revoked because
// the window closed) would strand a team with access nobody can take away.
func (u *UseCase) RevokeAccess(ctx context.Context, assignmentID string) error {
	peerIDs, err := u.leases.RevokeLease(ctx, assignmentID)
	if err != nil {
		return fmt.Errorf("access: revoke lease %s: %w", assignmentID, err)
	}
	if len(peerIDs) == 0 {
		// No active lease: already revoked or never granted. There is no peer
		// to deregister and nothing was deregistered before — a clean no-op.
		return nil
	}

	// The lease is already revoked (the authoritative record of access is
	// gone) before the data plane is touched. A deregister failure here is
	// surfaced rather than swallowed, but it cannot strand a team with a live
	// lease — the record is already revoked, and the data plane's peer store
	// is in-memory, so a data plane that is down is not routing anyone.
	for _, peerID := range peerIDs {
		if err := u.dataplane.DeregisterPeer(ctx, peerID); err != nil {
			return fmt.Errorf("access: deregister peer %s: %w", assignmentID, err)
		}
	}
	return u.leases.MarkDeregistered(ctx, peerIDs)
}

// ReconcileRevocations retries data-plane deletion for leases already revoked
// in PostgreSQL but not yet confirmed deregistered.
func (u *UseCase) ReconcileRevocations(ctx context.Context) error {
	leases, err := u.leases.PendingDeregistration(ctx)
	if err != nil {
		return err
	}
	for _, lease := range leases {
		if err := u.dataplane.DeregisterPeer(ctx, lease.PeerID); err != nil {
			return err
		}
		if err := u.leases.MarkDeregistered(ctx, []string{lease.PeerID}); err != nil {
			return err
		}
	}
	return nil
}

func (u *UseCase) ReconcileExpired(ctx context.Context, now time.Time) error {
	ids, err := u.leases.ExpiredAssignments(ctx, now)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if err := u.RevokeAccess(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

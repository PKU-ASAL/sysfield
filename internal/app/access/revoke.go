package access

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// RevokeAccess invalidates the package and retries every unconfirmed peer.
// A revoked database row alone does not prove that traffic has stopped.
func (u *UseCase) RevokeAccess(ctx context.Context, assignmentID string) error {
	u.mutation.Lock()
	defer u.mutation.Unlock()
	peerIDs, err := u.leases.RevokeLease(ctx, assignmentID)
	if err != nil {
		return fmt.Errorf("access: revoke lease %s: %w", assignmentID, err)
	}
	if len(peerIDs) == 0 {
		// No active lease: already revoked or never granted. There is no peer
		// to deregister and nothing was deregistered before — a clean no-op.
		return nil
	}

	// Only a confirmed deletion releases the address for another peer.
	var errs []error
	for _, peerID := range peerIDs {
		if err := u.dataplane.DeregisterPeer(ctx, peerID); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := u.leases.MarkDeregistered(ctx, []string{peerID}); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// ReconcileRevocations retries data-plane deletion for leases already revoked
// in PostgreSQL but not yet confirmed deregistered.
func (u *UseCase) ReconcileRevocations(ctx context.Context) error {
	leases, err := u.leases.PendingDeregistration(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, lease := range leases {
		u.mutation.Lock()
		err := u.dataplane.DeregisterPeer(ctx, lease.PeerID)
		if err == nil {
			err = u.leases.MarkDeregistered(ctx, []string{lease.PeerID})
		}
		u.mutation.Unlock()
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}
func (u *UseCase) ReconcileExpired(ctx context.Context, now time.Time) error {
	ids, err := u.leases.ExpiredAssignments(ctx, now)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range ids {
		if err := u.RevokeAccess(ctx, id); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

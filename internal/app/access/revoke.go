package access

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"time"

	coreaccess "github.com/pku-asal/cyberfield/internal/core/access"
)

// sweepItemTimeout bounds one item of a background sweep, from start to finish —
// including any wait for the mutation lock, so one item cannot consume more than
// its slice of the round. Deregistration is a UAPI write on a local HTTP service,
// so a healthy item is nowhere near this bound; the point is that a data plane
// which stops answering costs one item its slice instead of the whole round's
// budget, which would leave every item behind it unprocessed until the next tick.
// An item cut short this way is logged and retried next tick, never half-applied.
const sweepItemTimeout = 2 * time.Second

// rotate returns the keys after cursor first and wraps around, so a round that
// ends early resumes beyond what it already reached. Sorting first makes the
// order independent of the query's ORDER BY: at this scale a stable order that
// always starts with the same items is exactly what starves the rest.
func rotate(keys []string, cursor string) []string {
	sorted := append([]string(nil), keys...)
	sort.Strings(sorted)
	start := sort.Search(len(sorted), func(i int) bool { return sorted[i] > cursor })
	out := make([]string, 0, len(sorted))
	for i := range sorted {
		out = append(out, sorted[(start+i)%len(sorted)])
	}
	return out
}

// RevokeAccess invalidates the package and retries every unconfirmed peer.
// A revoked database row alone does not prove that traffic has stopped.
func (u *UseCase) RevokeAccess(ctx context.Context, assignmentID string) error {
	if u.coordinator != nil {
		return u.coordinator.Run(ctx, assignmentID, func(runCtx context.Context) error {
			u.mutation.Lock()
			defer u.mutation.Unlock()
			return u.revokeAccess(runCtx, assignmentID)
		})
	}
	u.mutation.Lock()
	defer u.mutation.Unlock()
	return u.revokeAccess(ctx, assignmentID)
}

func (u *UseCase) revokeAccess(ctx context.Context, assignmentID string) error {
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
	u.sweepMu.Lock()
	defer u.sweepMu.Unlock()
	leases, err := u.leases.PendingDeregistration(ctx)
	if err != nil {
		return err
	}
	keys := make([]string, 0, len(leases))
	byPeer := make(map[string]coreaccess.AccessLease, len(leases))
	for _, lease := range leases {
		keys = append(keys, lease.PeerID)
		byPeer[lease.PeerID] = lease
	}

	var errs []error
	for _, peerID := range rotate(keys, u.revokeCursor) {
		// Stop at the deadline instead of walking the rest: an item attempted on
		// an expired context fails instantly, which would advance the cursor to
		// the end of the list and undo the rotation's whole point.
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		// Advance before the attempt, so a round cut short by its deadline
		// resumes after this peer rather than retrying it forever.
		u.revokeCursor = peerID
		item, cancel := context.WithTimeout(ctx, sweepItemTimeout)
		work := func(runCtx context.Context) error {
			u.mutation.Lock()
			defer u.mutation.Unlock()
			err := u.dataplane.DeregisterPeer(runCtx, peerID)
			if err == nil {
				err = u.leases.MarkDeregistered(runCtx, []string{peerID})
			}
			return err
		}
		var err error
		if u.coordinator != nil {
			err = u.coordinator.Run(item, byPeer[peerID].AssignmentID, work)
		} else {
			err = work(item)
		}
		cancel()
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (u *UseCase) ReconcileExpired(ctx context.Context, now time.Time) error {
	u.sweepMu.Lock()
	defer u.sweepMu.Unlock()
	ids, err := u.leases.ExpiredAssignments(ctx, now)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range rotate(ids, u.expiryCursor) {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		u.expiryCursor = id
		// An item cut short is safe to retry: RevokeLease marks every peer of the
		// assignment revoked in one transaction, and whatever was not deregistered
		// is still pending, so the revocation sweep picks it up.
		item, cancel := context.WithTimeout(ctx, sweepItemTimeout)
		err := u.RevokeAccess(item, id)
		cancel()
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// RevokePeerWithinScope compensates only the receipt's peer. It must never
// invalidate a later package or revoke other peers for the same assignment.
// Reservation is retained until the data plane confirms deletion.
func (u *UseCase) RevokePeerWithinScope(ctx context.Context, peerID string) error {
	u.mutation.Lock()
	defer u.mutation.Unlock()
	if err := u.leases.RevokePeer(ctx, peerID); err != nil {
		return err
	}
	if err := u.dataplane.DeregisterPeer(ctx, peerID); err != nil {
		return err
	}
	return u.leases.MarkDeregistered(ctx, []string{peerID})
}

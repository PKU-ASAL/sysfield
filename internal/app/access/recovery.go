package access

import (
	"context"
	"errors"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/app/coordination"
	"slices"
	"sort"
	"sync"
	"time"

	coreaccess "github.com/pku-asal/cyberfield/internal/core/access"
)

// recoveryAttemptTimeout bounds one peer's restoration: the registration plus
// the re-read that decides whether it may stand.
const recoveryAttemptTimeout = 2 * time.Second

// CoordinateRecovery wires the same outer gate the HTTP and lifecycle writes
// take, so a recovery round never interleaves with a grant or a revoke. Both
// sides acquire that gate first and the mutation lock second, never the reverse.
// It is one process's mutex, not a distributed lock: a second control plane
// would need a database-level claim.
func (u *UseCase) CoordinateRecovery(gate sync.Locker) *UseCase {
	u.recoveryGate = gate
	return u
}

// CoordinateRecoveryWith scopes each peer replay by assignment, allowing
// unrelated teams to recover concurrently while preserving grant/revoke order.
func (u *UseCase) CoordinateRecoveryWith(c coordination.Coordinator) *UseCase {
	u.recoveryCoordinator = c
	u.recoveryGate = nil
	return u
}

// ReconcileActive restores the peers of every still-valid persisted lease, so a
// WireGuard data plane that restarted comes back holding the access that was
// already handed out. It replays records the grant path already wrote and mints
// nothing: no keypair, no address, no package. A team recovers by reconnecting
// with the credential it holds, which is why a restart does not force it to
// download a new one.
//
// Every peer is re-read under the mutation lock before it is touched, so a
// revocation either lands before that read (the peer is not registered at all)
// or after it, where the re-read below sees it and compensates. The round
// resumes after the last peer the previous round reached, so a round cut short
// by its deadline does not starve the same tail every time.
func (u *UseCase) ReconcileActive(ctx context.Context) error {
	// A round that outlives its tick is skipped rather than queued; the next
	// tick re-derives its work from the database anyway.
	if !u.recovery.TryLock() {
		// Reported rather than silent: a round parked behind a gate holder that
		// never returns would otherwise stop recovery for good without a single
		// log line to say so.
		return errors.New("previous round has not finished")
	}
	defer u.recovery.Unlock()

	candidates, err := u.leases.RecoveryCandidates(ctx, u.clock.Now())
	if err != nil {
		return err
	}
	sort.Strings(candidates)
	first := sort.Search(len(candidates), func(i int) bool { return candidates[i] > u.recoveryCursor })

	var errs []error
	for i := range candidates {
		if err := ctx.Err(); err != nil {
			return errors.Join(append(errs, err)...)
		}
		peerID := candidates[(first+i)%len(candidates)]
		u.recoveryCursor = peerID
		attempt, cancel := context.WithTimeout(ctx, recoveryAttemptTimeout)
		err := u.restorePeer(attempt, peerID)
		cancel()
		if err != nil {
			errs = append(errs, fmt.Errorf("access: restore peer %s: %w", peerID, err))
		}
	}
	return errors.Join(errs...)
}

// restorePeer re-registers one persisted peer. Registration is only a hint to a
// healthy data plane: what makes it safe is that the lease is read, and read
// again afterwards, while every grant and revoke path is held off.
func (u *UseCase) restorePeer(ctx context.Context, peerID string) error {
	if u.recoveryCoordinator != nil {
		lease, valid, err := u.leases.RecoverableLease(ctx, peerID, u.clock.Now())
		if err != nil {
			return err
		}
		if !valid {
			return nil
		}
		return u.recoveryCoordinator.Run(ctx, lease.AssignmentID, func(runCtx context.Context) error { return u.restorePeerWithinScope(runCtx, peerID) })
	}
	return u.restorePeerWithinScope(ctx, peerID)
}

func (u *UseCase) restorePeerWithinScope(ctx context.Context, peerID string) error {
	if u.recoveryCoordinator == nil && u.recoveryGate != nil {
		u.recoveryGate.Lock()
		defer u.recoveryGate.Unlock()
	}
	unlock := u.lockMutation()
	defer unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	lease, valid, err := u.leases.RecoverableLease(ctx, peerID, u.clock.Now())
	if err != nil {
		return err
	}
	if !valid {
		// Revoked, expired, archived or superseded: nothing to restore, and
		// nothing registered by this round to take back.
		return nil
	}
	registerErr := u.dataplane.RegisterPeer(ctx, lease.PeerAccess())

	// Registration may have taken effect even when its response was lost, and
	// the lease may have stopped being valid while it was in flight. Re-read on
	// a context that outlives the caller's deadline: skipping the compensation
	// because the round ran out of time is the outcome it exists to prevent.
	verify, cancel := context.WithTimeout(context.WithoutCancel(ctx), recoveryAttemptTimeout)
	defer cancel()
	current, valid, err := u.leases.RecoverableLease(verify, peerID, u.clock.Now())
	if err != nil {
		return errors.Join(registerErr, err)
	}
	if !valid {
		return errors.Join(registerErr, u.withdraw(verify, peerID))
	}
	if !sameRecoveryGrant(lease, current) {
		// A live lease whose authorization changed between the two reads: leave
		// the peer alone rather than yank access from a team mid-round, report
		// it, and let the next round install the current authorization.
		return errors.Join(registerErr, errors.New("authorization changed during recovery"))
	}
	// A valid lease survives a failed registration: the replay is idempotent,
	// and revoking it would invalidate the package the team is still using.
	return registerErr
}

// withdraw takes back a registration this round installed for a lease that
// turned out to be ineligible, by the same steps a revocation takes — so the
// address is released only once deregistration is confirmed.
func (u *UseCase) withdraw(ctx context.Context, peerID string) error {
	var errs []error
	if err := u.leases.RevokePeer(ctx, peerID); err != nil {
		errs = append(errs, err)
	}
	if err := u.dataplane.DeregisterPeer(ctx, peerID); err != nil {
		// The address must not be released: the data plane still holds the peer,
		// so reusing the address would make the next team's registration fail
		// against it, and a row already marked deregistered is never retried.
		// Left pending here, the revocation sweep keeps trying the deletion.
		return errors.Join(append(errs, err)...)
	}
	// MarkDeregistered only touches revoked leases, so a failed revoke above
	// leaves the address reserved even though the deletion is confirmed.
	if err := u.leases.MarkDeregistered(ctx, []string{peerID}); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// sameRecoveryGrant reports whether two reads describe the same authorization.
// A difference means the policy installed above is no longer the authorized one.
func sameRecoveryGrant(a, b coreaccess.AccessLease) bool {
	return a.PeerID == b.PeerID &&
		a.AssignmentID == b.AssignmentID &&
		a.Generation == b.Generation &&
		a.TunnelIP == b.TunnelIP &&
		a.ExpiresAt.Equal(b.ExpiresAt) &&
		slices.Equal(a.DestinationCIDRs, b.DestinationCIDRs)
}

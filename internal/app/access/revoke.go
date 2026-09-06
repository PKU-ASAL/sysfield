package access

import (
	"context"
	"fmt"
)

// RevokeAccess marks the team's lease revoked and deregisters its peer from the
// data plane. It is idempotent by construction: the lease store treats a revoke
// of an already-revoked or absent lease as a no-op (returning no peer), and the
// data plane's deregister treats an absent peer as success. The use case does
// no readiness or window checking here — revoking a credential is always
// allowed, because the alternative (a credential that cannot be revoked because
// the window closed) would strand a team with access nobody can take away.
func (u *UseCase) RevokeAccess(ctx context.Context, assignmentID string) error {
	peerID, err := u.leases.RevokeLease(ctx, assignmentID)
	if err != nil {
		return fmt.Errorf("access: revoke lease %s: %w", assignmentID, err)
	}
	if peerID == "" {
		// No active lease: already revoked or never granted. There is no peer
		// to deregister and nothing was deregistered before — a clean no-op.
		return nil
	}

	// The lease is already revoked (the authoritative record of access is
	// gone) before the data plane is touched. A deregister failure here is
	// surfaced rather than swallowed, but it cannot strand a team with a live
	// lease — the record is already revoked, and the data plane's peer store
	// is in-memory, so a data plane that is down is not routing anyone.
	if err := u.dataplane.DeregisterPeer(ctx, peerID); err != nil {
		return fmt.Errorf("access: deregister peer %s: %w", assignmentID, err)
	}
	return nil
}

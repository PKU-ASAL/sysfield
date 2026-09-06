package access

import (
	"context"
	"fmt"
)

// RevokeAccess marks the team's lease revoked. It is idempotent by construction:
// the lease store treats a revoke of an already-revoked or absent lease as a
// no-op, not an error, so an operator may revoke twice without a second
// failure. The use case does no readiness or window checking here — revoking a
// credential is always allowed, because the alternative (a credential that
// cannot be revoked because the window closed) would strand a team with access
// nobody can take away.
func (u *UseCase) RevokeAccess(ctx context.Context, assignmentID string) error {
	if err := u.leases.RevokeLease(ctx, assignmentID); err != nil {
		return fmt.Errorf("access: revoke lease %s: %w", assignmentID, err)
	}
	return nil
}

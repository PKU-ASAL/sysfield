package access

import "context"

// ScopedMutations exposes inner operations only to lifecycle/reconcile callers
// that already own the same team channel. It cannot reacquire outer ownership.
type ScopedMutations struct{ u *UseCase }

func (u *UseCase) WithinScope() ScopedMutations { return ScopedMutations{u} }
func (s ScopedMutations) RevokeAccess(ctx context.Context, id string) error {
	return s.u.revokeAccess(ctx, id)
}

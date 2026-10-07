package access

import "context"

// ScopedMutations exposes inner operations only to lifecycle/reconcile callers
// that already own the same team channel. It cannot reacquire outer ownership.
type ScopedMutations struct{ u *UseCase }

func (u *UseCase) WithinScope() ScopedMutations { return ScopedMutations{u} }
func (s ScopedMutations) RevokeAccess(ctx context.Context, id string) error {
	unlock := s.u.lockMutation()
	defer unlock()
	return s.u.revokeAccess(ctx, id)
}

// Both modern entrypoints must be configured before dropping the compatibility
// mutex. Partial configurations remain serialized rather than race recovery.
func (u *UseCase) lockMutation() func() {
	if u.coordinator != nil && u.recoveryCoordinator != nil {
		return func() {}
	}
	u.mutation.Lock()
	return u.mutation.Unlock
}

package coordination

import "context"

// AssignmentScopes resolves only immutable ownership before queueing. The
// callback must reload mutable assignment/lifecycle state after admission.
func AssignmentScopes(c ResourceCoordinator, resolve func(context.Context, string) (ParticipantScope, error)) Coordinator {
	return Func(func(ctx context.Context, id string, fn func(context.Context) error) error {
		scope, err := resolve(ctx, id)
		if err != nil {
			return err
		}
		return c.RunParticipants(ctx, scope, fn)
	})
}

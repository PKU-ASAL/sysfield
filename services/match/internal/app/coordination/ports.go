// Package coordination owns application-level serialization around external
// resource mutations. It intentionally knows nothing about the runtime or storage.
package coordination

import "context"

// Coordinator runs one mutation for a resource scope. Implementations must
// honor cancellation while a caller is waiting and must not invoke fn after
// its context has been cancelled.
type Coordinator interface {
	Run(context.Context, string, func(context.Context) error) error
}

// Func adapts a function to Coordinator for tests and small call sites.
type Func func(context.Context, string, func(context.Context) error) error

func (f Func) Run(ctx context.Context, key string, fn func(context.Context) error) error {
	return f(ctx, key, fn)
}

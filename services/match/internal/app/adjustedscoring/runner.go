package adjustedscoring

import (
	"context"
	"time"
)

// Run refreshes a bounded batch on the production cadence until cancellation.
func Run(ctx context.Context, worker interface {
	Tick(context.Context, int) error
}, report func(error)) {
	timer := time.NewTicker(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			step, cancel := context.WithTimeout(ctx, 10*time.Second)
			err := worker.Tick(step, 20)
			cancel()
			if err != nil && ctx.Err() == nil && report != nil {
				report(err)
			}
		}
	}
}

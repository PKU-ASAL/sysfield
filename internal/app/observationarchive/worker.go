package observationarchive

import (
	"context"
	"errors"
	"time"
)

type LocalRepresentation struct {
	Topology      string
	Sequence      uint64
	File          string
	PhysicalBytes int64
	SHA256        string
}
type CompressionStore interface {
	RegisterCompression(context.Context, Segment, bool) error
	Claim(context.Context, string, int, string) (MaintenanceTask, error)
	CompleteCompression(context.Context, MaintenanceTask, LocalRepresentation) error
	Fail(context.Context, int64, string, string) error
}
type CompressionSource interface {
	Discover(context.Context, func(Segment, bool) error) error
	Compress(context.Context, MaintenanceTask) (LocalRepresentation, error)
}
type Worker struct {
	Store  CompressionStore
	Source CompressionSource
	Owner  string
}

func (w Worker) Discover(ctx context.Context) error {
	return w.Source.Discover(ctx, func(segment Segment, present bool) error { return w.Store.RegisterCompression(ctx, segment, present) })
}

// Step uses a fixed lease and bounds external work to its original deadline.
// Published files survive transaction failure; retry validates them again.
func (w Worker) Step(ctx context.Context) error {
	task, err := w.Store.Claim(ctx, w.Owner, 300, "compress")
	if err != nil {
		return err
	}
	jobCtx, cancel := context.WithDeadline(ctx, task.LeaseUntil.Add(-time.Second))
	defer cancel()
	result, err := w.Source.Compress(jobCtx, task)
	if err != nil {
		reason := "verification_failed"
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			reason = "interrupted"
		}
		reportCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer stop()
		return errors.Join(err, w.Store.Fail(reportCtx, task.ID, task.LeaseToken, reason))
	}
	return w.Store.CompleteCompression(jobCtx, task, result)
}

package river

import (
	"context"
	"errors"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/riverqueue/river"
)

type DestroyWorker struct {
	river.WorkerDefaults[DestroyArgs]
	handle   func(context.Context, sandbox.DestroyJob) error
	finalize func(context.Context, sandbox.DestroyJob, error) error
}

func NewDestroyWorker(handle func(context.Context, sandbox.DestroyJob) error) *DestroyWorker {
	return &DestroyWorker{handle: handle}
}
func (w *DestroyWorker) WithFinalizer(f func(context.Context, sandbox.DestroyJob, error) error) *DestroyWorker {
	w.finalize = f
	return w
}
func (w *DestroyWorker) Work(ctx context.Context, job *river.Job[DestroyArgs]) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("destroy worker panic")
		}
	}()
	err = w.handle(ctx, sandbox.DestroyJob{SandboxID: job.Args.SandboxID, Generation: job.Args.Generation, LeaseGeneration: job.Args.LeaseGeneration})
	if errors.Is(err, sandbox.ErrDiscard) {
		return nil
	}
	var retry *sandbox.RetryAfterError
	if errors.As(err, &retry) {
		return river.JobSnooze(retry.After)
	}
	var terminal *sandbox.TerminalDestroyError
	if errors.As(err, &terminal) && w.finalize != nil {
		if finalErr := w.finalize(ctx, sandbox.DestroyJob{SandboxID: job.Args.SandboxID, Generation: job.Args.Generation, LeaseGeneration: job.Args.LeaseGeneration}, err); finalErr != nil {
			return river.JobSnooze(time.Second)
		}
		return nil
	}
	if err != nil && w.finalize != nil && job.JobRow != nil && job.Attempt >= job.MaxAttempts {
		if finalErr := w.finalize(ctx, sandbox.DestroyJob{SandboxID: job.Args.SandboxID, Generation: job.Args.Generation, LeaseGeneration: job.Args.LeaseGeneration}, err); finalErr != nil {
			return river.JobSnooze(time.Second)
		}
		return nil
	}
	return err
}
func (w *DestroyWorker) NextRetry(job *river.Job[DestroyArgs]) time.Time {
	return time.Now().Add(time.Second * time.Duration(1<<min(job.Attempt-1, 6)))
}

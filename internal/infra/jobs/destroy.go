package jobs

import (
	"context"
	"errors"
	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/riverqueue/river"
	"time"
)

type DestroyWorker struct {
	river.WorkerDefaults[DestroyArgs]
	handle   func(context.Context, core.DestroyJob) error
	finalize func(context.Context, core.DestroyJob, error) error
}

func NewDestroyWorker(handle func(context.Context, core.DestroyJob) error) *DestroyWorker {
	return &DestroyWorker{handle: handle}
}
func (w *DestroyWorker) WithFinalizer(f func(context.Context, core.DestroyJob, error) error) *DestroyWorker {
	w.finalize = f
	return w
}
func (w *DestroyWorker) Work(ctx context.Context, job *river.Job[DestroyArgs]) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("destroy worker panic")
		}
	}()
	err = w.handle(ctx, core.DestroyJob{SandboxID: job.Args.SandboxID, Generation: job.Args.Generation, LeaseGeneration: job.Args.LeaseGeneration})
	if err != nil && w.finalize != nil && job.JobRow != nil && job.Attempt >= job.MaxAttempts {
		if finalErr := w.finalize(ctx, core.DestroyJob{SandboxID: job.Args.SandboxID, Generation: job.Args.Generation, LeaseGeneration: job.Args.LeaseGeneration}, err); finalErr != nil {
			return river.JobSnooze(time.Second)
		}
		return nil
	}
	return err
}
func (w *DestroyWorker) NextRetry(job *river.Job[DestroyArgs]) time.Time {
	return time.Now().Add(time.Second * time.Duration(1<<min(job.Attempt-1, 6)))
}

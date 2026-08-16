package jobs

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/riverqueue/river"
	"time"
)

type AccessApplyWorker struct {
	river.WorkerDefaults[AccessApplyArgs]
	Handle func(context.Context, core.AccessJob) error
}

func (w *AccessApplyWorker) Work(ctx context.Context, j *river.Job[AccessApplyArgs]) error {
	return w.Handle(ctx, core.AccessJob{LeaseID: j.Args.LeaseID, SandboxID: j.Args.SandboxID, Generation: j.Args.Generation})
}
func (w *AccessApplyWorker) NextRetry(j *river.Job[AccessApplyArgs]) time.Time {
	return time.Now().Add(time.Second * time.Duration(1<<min(j.Attempt-1, 6)))
}

type AccessRevokeWorker struct {
	river.WorkerDefaults[AccessRevokeArgs]
	Handle func(context.Context, core.AccessJob) error
}

func (w *AccessRevokeWorker) Work(ctx context.Context, j *river.Job[AccessRevokeArgs]) error {
	return w.Handle(ctx, core.AccessJob{LeaseID: j.Args.LeaseID})
}
func (w *AccessRevokeWorker) NextRetry(j *river.Job[AccessRevokeArgs]) time.Time {
	return time.Now().Add(time.Second * time.Duration(1<<min(j.Attempt-1, 6)))
}

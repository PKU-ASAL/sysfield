package river

import (
	"context"
	"errors"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/riverqueue/river"
)

type AccessApplyWorker struct {
	river.WorkerDefaults[AccessApplyArgs]
	Handle   func(context.Context, access.AccessJob) error
	finalize func(context.Context, access.AccessJob, error) error
}

func (w *AccessApplyWorker) WithFinalizer(finalize func(context.Context, access.AccessJob, error) error) *AccessApplyWorker {
	w.finalize = finalize
	return w
}
func (w *AccessApplyWorker) Work(ctx context.Context, j *river.Job[AccessApplyArgs]) (err error) {
	job := access.AccessJob{LeaseID: j.Args.LeaseID, SandboxID: j.Args.SandboxID, Generation: j.Args.Generation}
	defer func() {
		if recover() != nil {
			err = errors.New("access apply worker panic")
			err = finalizeAccessAttempt(ctx, j.Attempt, j.MaxAttempts, j.JobRow != nil, job, err, w.finalize)
		}
	}()
	err = w.Handle(ctx, job)
	return finalizeAccessAttempt(ctx, j.Attempt, j.MaxAttempts, j.JobRow != nil, job, err, w.finalize)
}
func (w *AccessApplyWorker) NextRetry(j *river.Job[AccessApplyArgs]) time.Time {
	return time.Now().Add(accessRetryDelay(j.Attempt))
}

type AccessRevokeWorker struct {
	river.WorkerDefaults[AccessRevokeArgs]
	Handle   func(context.Context, access.AccessJob) error
	finalize func(context.Context, access.AccessJob, error) error
}

func (w *AccessRevokeWorker) WithFinalizer(finalize func(context.Context, access.AccessJob, error) error) *AccessRevokeWorker {
	w.finalize = finalize
	return w
}
func (w *AccessRevokeWorker) Work(ctx context.Context, j *river.Job[AccessRevokeArgs]) (err error) {
	job := access.AccessJob{LeaseID: j.Args.LeaseID}
	defer func() {
		if recover() != nil {
			err = errors.New("access revoke worker panic")
			err = finalizeAccessAttempt(ctx, j.Attempt, j.MaxAttempts, j.JobRow != nil, job, err, w.finalize)
		}
	}()
	err = w.Handle(ctx, job)
	return finalizeAccessAttempt(ctx, j.Attempt, j.MaxAttempts, j.JobRow != nil, job, err, w.finalize)
}
func (w *AccessRevokeWorker) NextRetry(j *river.Job[AccessRevokeArgs]) time.Time {
	return time.Now().Add(accessRetryDelay(j.Attempt))
}

func finalizeAccessAttempt(ctx context.Context, attempt, maxAttempts int, hasRow bool, job access.AccessJob, cause error, finalize func(context.Context, access.AccessJob, error) error) error {
	if cause == nil || finalize == nil || !hasRow || attempt < maxAttempts {
		return cause
	}
	if err := finalize(ctx, job, cause); err != nil {
		return river.JobSnooze(accessRetryDelay(attempt))
	}
	return nil
}

func accessRetryDelay(attempt int) time.Duration {
	return time.Second * time.Duration(1<<min(max(attempt, 1)-1, 6))
}

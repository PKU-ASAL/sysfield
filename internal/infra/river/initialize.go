package river

import (
	"context"
	"errors"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

type InitializeArgs struct {
	SandboxID  string                      `json:"sandbox_id" river:"unique"`
	Generation int64                       `json:"generation" river:"unique"`
	Lane       competition.PreparationLane `json:"lane" river:"unique"`
}

func (InitializeArgs) Kind() string { return "initialize_sandbox" }
func (a InitializeArgs) InsertOpts() river.InsertOpts {
	opts := initializationInsertOpts()
	if a.Lane.Normalize() == competition.PreparationLaneSerialized {
		opts.Queue = "competition-serialized"
	} else if a.Lane.Normalize() == competition.PreparationLaneParallel {
		opts.Queue = "competition-parallel"
	}
	return opts
}

type VerifyArgs struct {
	SandboxID  string `json:"sandbox_id" river:"unique"`
	Generation int64  `json:"generation" river:"unique"`
}

func (VerifyArgs) Kind() string { return "verify_sandbox" }
func (VerifyArgs) InsertOpts() river.InsertOpts {
	return initializationInsertOpts()
}

func initializationInsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 25, UniqueOpts: river.UniqueOpts{
		ByArgs: true,
		ByState: []rivertype.JobState{
			rivertype.JobStateAvailable,
			rivertype.JobStatePending,
			rivertype.JobStateRetryable,
			rivertype.JobStateRunning,
			rivertype.JobStateScheduled,
		},
	}}
}

type InitializeWorker struct {
	river.WorkerDefaults[InitializeArgs]
	handle   func(context.Context, initialization.InitializationJob) error
	finalize func(context.Context, initialization.InitializationJob, error) error
}

func (*InitializeWorker) Timeout(*river.Job[InitializeArgs]) time.Duration { return 31 * time.Minute }

func (w *InitializeWorker) WithFinalizer(finalize func(context.Context, initialization.InitializationJob, error) error) *InitializeWorker {
	w.finalize = finalize
	return w
}

func NewInitializeWorker(handle func(context.Context, initialization.InitializationJob) error) *InitializeWorker {
	return &InitializeWorker{handle: handle}
}

func (w *InitializeWorker) Work(ctx context.Context, job *river.Job[InitializeArgs]) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = errors.New("initialize worker panic")
			err = w.finalizeAttempt(ctx, job, err)
		}
	}()
	err = w.run(ctx, job.Args)
	return w.finalizeAttempt(ctx, job, err)
}

func (w *InitializeWorker) finalizeAttempt(ctx context.Context, job *river.Job[InitializeArgs], err error) error {
	if err != nil && w.finalize != nil && job.JobRow != nil && job.Attempt >= job.MaxAttempts {
		if finalizeErr := w.finalize(ctx, initialization.InitializationJob{SandboxID: job.Args.SandboxID, Generation: job.Args.Generation}, err); finalizeErr != nil {
			return river.JobSnooze(time.Second)
		}
		return nil
	}
	return err
}

func (w *InitializeWorker) run(ctx context.Context, args InitializeArgs) error {
	return translateWorkflowError(w.handle(ctx, initialization.InitializationJob{SandboxID: args.SandboxID, Generation: args.Generation}))
}

type VerifyWorker struct {
	river.WorkerDefaults[VerifyArgs]
	handle   func(context.Context, initialization.VerificationJob) error
	finalize func(context.Context, initialization.VerificationJob, error) error
}

func (*VerifyWorker) Timeout(*river.Job[VerifyArgs]) time.Duration { return 10 * time.Minute }

func (w *VerifyWorker) WithFinalizer(finalize func(context.Context, initialization.VerificationJob, error) error) *VerifyWorker {
	w.finalize = finalize
	return w
}

func NewVerifyWorker(handle func(context.Context, initialization.VerificationJob) error) *VerifyWorker {
	return &VerifyWorker{handle: handle}
}

func (w *VerifyWorker) Work(ctx context.Context, job *river.Job[VerifyArgs]) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = errors.New("verify worker panic")
			err = w.finalizeAttempt(ctx, job, err)
		}
	}()
	err = w.run(ctx, job.Args)
	return w.finalizeAttempt(ctx, job, err)
}

func (w *VerifyWorker) finalizeAttempt(ctx context.Context, job *river.Job[VerifyArgs], err error) error {
	if err != nil && w.finalize != nil && job.JobRow != nil && job.Attempt >= job.MaxAttempts {
		if finalizeErr := w.finalize(ctx, initialization.VerificationJob{SandboxID: job.Args.SandboxID, Generation: job.Args.Generation}, err); finalizeErr != nil {
			return river.JobSnooze(time.Second)
		}
		return nil
	}
	return err
}

func (w *VerifyWorker) run(ctx context.Context, args VerifyArgs) error {
	return translateWorkflowError(w.handle(ctx, initialization.VerificationJob{SandboxID: args.SandboxID, Generation: args.Generation}))
}

func translateWorkflowError(err error) error {
	if err == nil || errors.Is(err, initialization.ErrDiscard) {
		return nil
	}
	var retry *initialization.RetryAfterError
	if errors.As(err, &retry) {
		// Snooze instead of consuming a retry attempt: the sandbox workflow has
		// no attempt budget, so a fixed budget here would discard the job while
		// the sandbox is still converging. Matches the provision/destroy/abort
		// workers.
		return river.JobSnooze(retry.After)
	}
	return err
}

func initializationNextRetry(attempt int) time.Time {
	if attempt < 1 {
		attempt = 1
	}
	return time.Now().Add(time.Second * time.Duration(1<<min(attempt-1, 6)))
}

func (w *InitializeWorker) NextRetry(job *river.Job[InitializeArgs]) time.Time {
	return initializationNextRetry(job.Attempt)
}

func (w *VerifyWorker) NextRetry(job *river.Job[VerifyArgs]) time.Time {
	return initializationNextRetry(job.Attempt)
}

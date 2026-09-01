package river

import (
	"context"
	"errors"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// PrepareCompetitionArgs is deliberately an identity-only durable message.
// Workers reload the frozen Competition and Preparation item from PostgreSQL.
type PrepareCompetitionArgs struct {
	CompetitionID string                      `json:"competition_id" river:"unique"`
	PreparationID string                      `json:"preparation_id" river:"unique"`
	ItemID        string                      `json:"item_id" river:"unique"`
	Attempt       int                         `json:"attempt" river:"unique"`
	Lane          competition.PreparationLane `json:"lane" river:"unique"`
}

func (PrepareCompetitionArgs) Kind() string { return "prepare_competition_item" }
func (a PrepareCompetitionArgs) InsertOpts() river.InsertOpts {
	lane := a.Lane.Normalize()
	queue := "competition-parallel"
	if lane == competition.PreparationLaneSerialized {
		queue = "competition-serialized"
	}
	return river.InsertOpts{Queue: queue, MaxAttempts: 25, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

type ReplaceCompetitionArgs struct {
	CompetitionID string `json:"competition_id" river:"unique"`
	PreparationID string `json:"preparation_id" river:"unique"`
	ItemID        string `json:"item_id" river:"unique"`
	Attempt       int    `json:"attempt" river:"unique"`
}

type AbortCompetitionArgs struct {
	CompetitionID    string `json:"competition_id" river:"unique"`
	PreparationID    string `json:"preparation_id" river:"unique"`
	OperationID      string `json:"operation_id" river:"unique"`
	OperationVersion int64  `json:"operation_version" river:"unique"`
}

func (AbortCompetitionArgs) Kind() string { return "abort_competition_preparation" }
func (AbortCompetitionArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 100, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable,
		rivertype.JobStatePending,
		rivertype.JobStateRetryable,
		rivertype.JobStateRunning,
		rivertype.JobStateScheduled,
	}}}
}

func (ReplaceCompetitionArgs) Kind() string { return "replace_competition_item" }
func (ReplaceCompetitionArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 25, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

type CompetitionItemWorker struct {
	river.WorkerDefaults[PrepareCompetitionArgs]
	handle func(context.Context, PrepareCompetitionArgs) error
}

func NewCompetitionItemWorker(handle func(context.Context, PrepareCompetitionArgs) error) *CompetitionItemWorker {
	return &CompetitionItemWorker{handle: handle}
}

func (w *CompetitionItemWorker) Work(ctx context.Context, job *river.Job[PrepareCompetitionArgs]) error {
	if w.handle == nil {
		return errors.New("competition item worker handler is required")
	}
	return w.handle(ctx, job.Args)
}

func (w *CompetitionItemWorker) NextRetry(job *river.Job[PrepareCompetitionArgs]) time.Time {
	return time.Now().Add(time.Second * time.Duration(1<<min(job.Attempt-1, 6)))
}

// PreparationWorkflowWorker is the durable adapter for the competition
// preparation state machine. It carries only stable IDs; all mutable state is
// reloaded from the repository by the workflow, so a worker restart cannot
// resume from stale in-memory state.
type PreparationWorkflowWorker struct {
	river.WorkerDefaults[PrepareCompetitionArgs]
	workflow *competition.PreparationWorkflow
}

func (*PreparationWorkflowWorker) Timeout(*river.Job[PrepareCompetitionArgs]) time.Duration {
	return 20 * time.Minute
}

func NewPreparationWorkflowWorker(workflow *competition.PreparationWorkflow) *PreparationWorkflowWorker {
	return &PreparationWorkflowWorker{workflow: workflow}
}

func (w *PreparationWorkflowWorker) Work(ctx context.Context, job *river.Job[PrepareCompetitionArgs]) error {
	if w == nil || w.workflow == nil {
		return errors.New("preparation workflow is required")
	}
	err := w.workflow.RunItemAttemptForCompetition(ctx, job.Args.CompetitionID, job.Args.PreparationID, job.Args.ItemID, job.Args.Attempt)
	if errors.Is(err, competition.ErrPreparationItemFailed) || errors.Is(err, competition.ErrPreparationAttemptDone) {
		// Failure is durably recorded on the item. A separate replacement job
		// is required; redelivering the original job must not spin forever.
		return nil
	}
	// A RetryAfterError means the underlying sandbox workflow is still
	// converging (provisioning/initializing). Snooze rather than consume a
	// retry attempt: the sandbox workers have no attempt budget, so a fixed
	// budget here would discard this job and orphan the item while the
	// sandbox is still converging. The domain's StageTimeout, not the attempt
	// count, is what ends a stage that never converges.
	var retry *sandbox.RetryAfterError
	if errors.As(err, &retry) {
		return river.JobSnooze(retry.After)
	}
	// A cancelled context means this worker is shutting down, not that the item
	// failed. Snoozing keeps the attempt budget intact; returning the error
	// would consume one and eventually discard the job for a reason unrelated
	// to the item. Every rolling restart used to burn an attempt here.
	if errors.Is(err, context.Canceled) {
		return river.JobSnooze(time.Second)
	}
	return err
}

func (w *PreparationWorkflowWorker) NextRetry(job *river.Job[PrepareCompetitionArgs]) time.Time {
	return time.Now().Add(time.Second * time.Duration(1<<min(job.Attempt-1, 6)))
}

// PreparationReplacementWorker starts a replacement attempt and then runs the
// same convergent state machine. Keeping replacement as a separate River kind
// makes retries and audit history visible without changing item identity.
type PreparationReplacementWorker struct {
	river.WorkerDefaults[ReplaceCompetitionArgs]
	workflow *competition.PreparationWorkflow
}

func (*PreparationReplacementWorker) Timeout(*river.Job[ReplaceCompetitionArgs]) time.Duration {
	return 20 * time.Minute
}

func NewPreparationReplacementWorker(workflow *competition.PreparationWorkflow) *PreparationReplacementWorker {
	return &PreparationReplacementWorker{workflow: workflow}
}

func (w *PreparationReplacementWorker) Work(ctx context.Context, job *river.Job[ReplaceCompetitionArgs]) error {
	if w == nil || w.workflow == nil {
		return errors.New("preparation workflow is required")
	}
	if err := w.workflow.ReplaceItemForCompetition(ctx, job.Args.CompetitionID, job.Args.PreparationID, job.Args.ItemID, job.Args.Attempt); err != nil {
		if errors.Is(err, competition.ErrReplacementAttemptDone) {
			return nil
		}
		var retry *sandbox.RetryAfterError
		if errors.As(err, &retry) {
			return river.JobSnooze(retry.After)
		}
		return err
	}
	err := w.workflow.RunItemAttemptForCompetition(ctx, job.Args.CompetitionID, job.Args.PreparationID, job.Args.ItemID, job.Args.Attempt)
	if errors.Is(err, competition.ErrPreparationAttemptDone) {
		return nil
	}
	var retry *sandbox.RetryAfterError
	if errors.As(err, &retry) {
		return river.JobSnooze(retry.After)
	}
	return err
}

func (w *PreparationReplacementWorker) NextRetry(job *river.Job[ReplaceCompetitionArgs]) time.Time {
	return time.Now().Add(time.Second * time.Duration(1<<min(job.Attempt-1, 6)))
}

type PreparationAbortRunner interface {
	Run(context.Context, string) error
}

type PreparationAbortWorker struct {
	river.WorkerDefaults[AbortCompetitionArgs]
	coordinator PreparationAbortRunner
}

func NewPreparationAbortWorker(coordinator PreparationAbortRunner) *PreparationAbortWorker {
	return &PreparationAbortWorker{coordinator: coordinator}
}

func (w *PreparationAbortWorker) Work(ctx context.Context, job *river.Job[AbortCompetitionArgs]) (err error) {
	defer func() {
		if recover() != nil {
			err = errors.New("preparation abort worker panic")
		}
	}()
	if w == nil || w.coordinator == nil || job == nil || job.Args.CompetitionID == "" || job.Args.PreparationID == "" || job.Args.OperationID == "" || job.Args.OperationVersion < 1 {
		return errors.New("preparation abort coordinator and identities are required")
	}
	err = w.coordinator.Run(ctx, job.Args.OperationID)
	var retry *sandbox.RetryAfterError
	if errors.As(err, &retry) {
		return river.JobSnooze(retry.After)
	}
	return err
}

func (w *PreparationAbortWorker) NextRetry(job *river.Job[AbortCompetitionArgs]) time.Time {
	return time.Now().Add(time.Second * time.Duration(1<<min(job.Attempt-1, 6)))
}

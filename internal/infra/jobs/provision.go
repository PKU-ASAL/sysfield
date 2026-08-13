package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/workflow"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

type ProvisionArgs struct {
	SandboxID  string `json:"sandbox_id" river:"unique"`
	Generation int64  `json:"generation" river:"unique"`
}

type TerminalErrorHandler struct {
	finalize func(context.Context, core.ProvisionJob, error) error
}

func NewTerminalErrorHandler(finalize func(context.Context, core.ProvisionJob, error) error) *TerminalErrorHandler {
	return &TerminalErrorHandler{finalize: finalize}
}
func (h *TerminalErrorHandler) HandleError(ctx context.Context, row *rivertype.JobRow, jobErr error) *river.ErrorHandlerResult {
	if row.Kind != (ProvisionArgs{}).Kind() || row.Attempt < row.MaxAttempts {
		return nil
	}
	var args ProvisionArgs
	if json.Unmarshal(row.EncodedArgs, &args) != nil {
		return nil
	}
	_ = h.finalize(ctx, core.ProvisionJob{SandboxID: args.SandboxID, Generation: args.Generation}, jobErr)
	return nil
}
func (h *TerminalErrorHandler) HandlePanic(ctx context.Context, row *rivertype.JobRow, value any, trace string) *river.ErrorHandlerResult {
	return h.HandleError(ctx, row, fmt.Errorf("panic: %v", value))
}

func (ProvisionArgs) Kind() string { return "provision_sandbox" }
func (ProvisionArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 25, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

type ProvisionInserter interface {
	InsertProvision(context.Context, ProvisionArgs) error
}

type Dispatcher struct {
	store    core.JobIntentStore
	inserter ProvisionInserter
	lease    time.Duration
}

func NewDispatcher(store core.JobIntentStore, inserter ProvisionInserter, lease time.Duration) *Dispatcher {
	return &Dispatcher{store: store, inserter: inserter, lease: lease}
}

func (d *Dispatcher) Dispatch(ctx context.Context, limit int) (int, error) {
	intents, err := d.store.ClaimJobIntents(ctx, limit, d.lease)
	if err != nil {
		return 0, err
	}
	dispatched := 0
	for _, intent := range intents {
		if intent.Type != (ProvisionArgs{}).Kind() {
			if err := d.store.MarkJobIntentFailed(ctx, intent.Key, intent.ClaimToken, fmt.Sprintf("unsupported job intent type %q", intent.Type)); err != nil {
				return dispatched, err
			}
			continue
		}
		var job core.ProvisionJob
		if err := json.Unmarshal(intent.Payload, &job); err != nil {
			if failErr := d.store.MarkJobIntentFailed(ctx, intent.Key, intent.ClaimToken, fmt.Sprintf("malformed payload: %v", err)); failErr != nil {
				return dispatched, failErr
			}
			continue
		}
		if job.SandboxID == "" || job.Generation < 1 {
			if err := d.store.MarkJobIntentFailed(ctx, intent.Key, intent.ClaimToken, "invalid provision job payload"); err != nil {
				return dispatched, err
			}
			continue
		}
		args := ProvisionArgs{SandboxID: job.SandboxID, Generation: job.Generation}
		if err := d.inserter.InsertProvision(ctx, args); err != nil {
			return dispatched, err
		}
		if err := d.store.MarkJobIntentDispatched(ctx, intent.Key, intent.ClaimToken); err != nil {
			return dispatched, err
		}
		dispatched++
	}
	return dispatched, nil
}

type provisionHandler func(context.Context, core.ProvisionJob) error

type ProvisionWorker struct {
	river.WorkerDefaults[ProvisionArgs]
	handle provisionHandler
}

func NewProvisionWorker(handle func(context.Context, core.ProvisionJob) error) *ProvisionWorker {
	return &ProvisionWorker{handle: handle}
}

func (w *ProvisionWorker) Work(ctx context.Context, job *river.Job[ProvisionArgs]) error {
	return w.run(ctx, job.Args)
}
func (w *ProvisionWorker) run(ctx context.Context, args ProvisionArgs) error {
	err := w.handle(ctx, core.ProvisionJob{SandboxID: args.SandboxID, Generation: args.Generation})
	if err == nil || errors.Is(err, workflow.ErrDiscard) {
		return nil
	}
	var retry *workflow.RetryAfterError
	if errors.As(err, &retry) {
		return river.JobSnooze(retry.After)
	}
	return err
}

func (w *ProvisionWorker) NextRetry(job *river.Job[ProvisionArgs]) time.Time {
	attempt := job.Attempt
	if attempt < 1 {
		attempt = 1
	}
	shift := min(attempt-1, 6)
	return time.Now().Add(time.Second * time.Duration(1<<shift))
}

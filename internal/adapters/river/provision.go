package river

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/riverqueue/river"
)

type ProvisionArgs struct {
	SandboxID  string                      `json:"sandbox_id" river:"unique"`
	Generation int64                       `json:"generation" river:"unique"`
	Lane       competition.PreparationLane `json:"lane" river:"unique"`
}

func (ProvisionArgs) Kind() string { return "provision_sandbox" }
func (a ProvisionArgs) InsertOpts() river.InsertOpts {
	opts := river.InsertOpts{MaxAttempts: 25, UniqueOpts: river.UniqueOpts{ByArgs: true}}
	if a.Lane.Normalize() == competition.PreparationLaneSerialized {
		opts.Queue = "competition-serialized"
	} else if a.Lane.Normalize() == competition.PreparationLaneParallel {
		opts.Queue = "competition-parallel"
	}
	return opts
}

type JobInserter interface {
	InsertProvision(context.Context, ProvisionArgs) error
	InsertInitialize(context.Context, InitializeArgs) error
	InsertVerify(context.Context, VerifyArgs) error
}
type DestroyJobInserter interface {
	InsertDestroy(context.Context, DestroyArgs) error
}
type AccessJobInserter interface {
	InsertAccessApply(context.Context, AccessApplyArgs) error
	InsertAccessRevoke(context.Context, AccessRevokeArgs) error
}
type CompetitionJobInserter interface {
	EnqueuePreparationItem(context.Context, string, string, string, int, competition.PreparationLane) error
	EnqueuePreparationReplacement(context.Context, string, string, string, int) error
	EnqueuePreparationAbort(context.Context, string, string, string, int64) error
}
type AccessApplyArgs struct {
	LeaseID    string `json:"lease_id" river:"unique"`
	SandboxID  string `json:"sandbox_id" river:"unique"`
	Generation int64  `json:"generation" river:"unique"`
}

func (AccessApplyArgs) Kind() string { return "access_apply" }
func (AccessApplyArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 25, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

type AccessRevokeArgs struct {
	LeaseID string `json:"lease_id" river:"unique"`
}

func (AccessRevokeArgs) Kind() string { return "access_revoke" }
func (AccessRevokeArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 25, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

type DestroyArgs struct {
	SandboxID       string `json:"sandbox_id" river:"unique"`
	Generation      int64  `json:"generation" river:"unique"`
	LeaseGeneration int64  `json:"lease_generation" river:"unique"`
}

func (DestroyArgs) Kind() string { return "destroy_sandbox" }
func (DestroyArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 25, UniqueOpts: river.UniqueOpts{ByArgs: true}}
}

type Dispatcher struct {
	store    sandbox.JobIntentStore
	inserter JobInserter
	lease    time.Duration
}

func NewDispatcher(store sandbox.JobIntentStore, inserter JobInserter, lease time.Duration) *Dispatcher {
	return &Dispatcher{store: store, inserter: inserter, lease: lease}
}

func (d *Dispatcher) Dispatch(ctx context.Context, limit int) (int, error) {
	intents, err := d.store.ClaimJobIntents(ctx, limit, d.lease)
	if err != nil {
		return 0, err
	}
	dispatched := 0
	for _, intent := range intents {
		switch intent.Type {
		case (ProvisionArgs{}).Kind():
			var job sandbox.ProvisionJob
			if err := decodeJobPayload(intent.Payload, &job); err != nil || job.SandboxID == "" || job.Generation < 1 {
				if err := d.failIntent(ctx, intent, "invalid provision job payload", err); err != nil {
					return dispatched, err
				}
				continue
			}
			if err := d.inserter.InsertProvision(ctx, ProvisionArgs{SandboxID: job.SandboxID, Generation: job.Generation, Lane: competition.PreparationLane(job.ExecutionLane)}); err != nil {
				return dispatched, err
			}
		case (InitializeArgs{}).Kind():
			var job struct {
				SandboxID  string                      `json:"sandbox_id"`
				Generation int64                       `json:"generation"`
				Lane       competition.PreparationLane `json:"lane"`
			}
			if err := decodeJobPayload(intent.Payload, &job); err != nil || job.SandboxID == "" || job.Generation < 1 {
				if err := d.failIntent(ctx, intent, "invalid initialize job payload", err); err != nil {
					return dispatched, err
				}
				continue
			}
			if err := d.inserter.InsertInitialize(ctx, InitializeArgs{SandboxID: job.SandboxID, Generation: job.Generation, Lane: job.Lane}); err != nil {
				return dispatched, err
			}
		case (VerifyArgs{}).Kind():
			var job initialization.VerificationJob
			if err := decodeJobPayload(intent.Payload, &job); err != nil || job.SandboxID == "" || job.Generation < 1 {
				if err := d.failIntent(ctx, intent, "invalid verify job payload", err); err != nil {
					return dispatched, err
				}
				continue
			}
			if err := d.inserter.InsertVerify(ctx, VerifyArgs{SandboxID: job.SandboxID, Generation: job.Generation}); err != nil {
				return dispatched, err
			}
		case (DestroyArgs{}).Kind():
			inserter, ok := d.inserter.(DestroyJobInserter)
			if !ok {
				if err := d.failIntent(ctx, intent, "destroy jobs are not supported", nil); err != nil {
					return dispatched, err
				}
				continue
			}
			var job sandbox.DestroyJob
			if err := decodeJobPayload(intent.Payload, &job); err != nil || job.SandboxID == "" || job.Generation < 1 {
				if err := d.failIntent(ctx, intent, "invalid destroy job payload", err); err != nil {
					return dispatched, err
				}
				continue
			}
			if err := inserter.InsertDestroy(ctx, DestroyArgs{SandboxID: job.SandboxID, Generation: job.Generation, LeaseGeneration: job.LeaseGeneration}); err != nil {
				return dispatched, err
			}
		case (AccessApplyArgs{}).Kind(), (AccessRevokeArgs{}).Kind():
			inserter, ok := d.inserter.(AccessJobInserter)
			if !ok {
				if err := d.failIntent(ctx, intent, "access jobs are not supported", nil); err != nil {
					return dispatched, err
				}
				continue
			}
			var job access.AccessJob
			if err := decodeJobPayload(intent.Payload, &job); err != nil || job.LeaseID == "" {
				if err := d.failIntent(ctx, intent, "invalid access job payload", err); err != nil {
					return dispatched, err
				}
				continue
			}
			if intent.Type == (AccessApplyArgs{}).Kind() {
				if err := inserter.InsertAccessApply(ctx, AccessApplyArgs{LeaseID: job.LeaseID, SandboxID: job.SandboxID, Generation: job.Generation}); err != nil {
					return dispatched, err
				}
			} else {
				if err := inserter.InsertAccessRevoke(ctx, AccessRevokeArgs{LeaseID: job.LeaseID}); err != nil {
					return dispatched, err
				}
			}
		case (PrepareCompetitionArgs{}).Kind():
			inserter, ok := d.inserter.(CompetitionJobInserter)
			if !ok {
				if err := d.failIntent(ctx, intent, "competition jobs are not supported", nil); err != nil {
					return dispatched, err
				}
				continue
			}
			var job PrepareCompetitionArgs
			if err := decodeJobPayload(intent.Payload, &job); err != nil || job.CompetitionID == "" || job.PreparationID == "" || job.ItemID == "" || job.Attempt < 1 {
				if err := d.failIntent(ctx, intent, "invalid competition preparation payload", err); err != nil {
					return dispatched, err
				}
				continue
			}
			if err := inserter.EnqueuePreparationItem(ctx, job.CompetitionID, job.PreparationID, job.ItemID, job.Attempt, job.Lane); err != nil {
				return dispatched, err
			}
		case (ReplaceCompetitionArgs{}).Kind():
			inserter, ok := d.inserter.(CompetitionJobInserter)
			if !ok {
				if err := d.failIntent(ctx, intent, "competition jobs are not supported", nil); err != nil {
					return dispatched, err
				}
				continue
			}
			var job ReplaceCompetitionArgs
			if err := decodeJobPayload(intent.Payload, &job); err != nil || job.CompetitionID == "" || job.PreparationID == "" || job.ItemID == "" || job.Attempt < 1 {
				if err := d.failIntent(ctx, intent, "invalid competition replacement payload", err); err != nil {
					return dispatched, err
				}
				continue
			}
			if err := inserter.EnqueuePreparationReplacement(ctx, job.CompetitionID, job.PreparationID, job.ItemID, job.Attempt); err != nil {
				return dispatched, err
			}
		case (AbortCompetitionArgs{}).Kind():
			inserter, ok := d.inserter.(CompetitionJobInserter)
			if !ok {
				if err := d.failIntent(ctx, intent, "competition abort jobs are not supported", nil); err != nil {
					return dispatched, err
				}
				continue
			}
			var job AbortCompetitionArgs
			if err := decodeJobPayload(intent.Payload, &job); err != nil || job.CompetitionID == "" || job.PreparationID == "" || job.OperationID == "" || job.OperationVersion < 1 {
				if err := d.failIntent(ctx, intent, "invalid competition abort payload", err); err != nil {
					return dispatched, err
				}
				continue
			}
			if err := inserter.EnqueuePreparationAbort(ctx, job.CompetitionID, job.PreparationID, job.OperationID, job.OperationVersion); err != nil {
				return dispatched, err
			}
		default:
			if err := d.store.MarkJobIntentFailed(ctx, intent.Key, intent.ClaimToken, fmt.Sprintf("unsupported job intent type %q", intent.Type)); err != nil {
				return dispatched, err
			}
			continue
		}
		if err := d.store.MarkJobIntentDispatched(ctx, intent.Key, intent.ClaimToken); err != nil {
			return dispatched, err
		}
		dispatched++
	}
	return dispatched, nil
}

func decodeJobPayload(payload []byte, dst any) error {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return errors.New("payload contains trailing data")
	}
	return nil
}

func (d *Dispatcher) failIntent(ctx context.Context, intent sandbox.JobIntent, message string, cause error) error {
	if cause != nil {
		message = fmt.Sprintf("%s: %v", message, cause)
	}
	return d.store.MarkJobIntentFailed(ctx, intent.Key, intent.ClaimToken, message)
}

type provisionHandler func(context.Context, sandbox.ProvisionJob) error

type ProvisionWorker struct {
	river.WorkerDefaults[ProvisionArgs]
	handle   provisionHandler
	finalize func(context.Context, sandbox.ProvisionJob, error) error
}

func NewProvisionWorker(handle func(context.Context, sandbox.ProvisionJob) error) *ProvisionWorker {
	return &ProvisionWorker{handle: handle}
}
func (w *ProvisionWorker) WithFinalizer(f func(context.Context, sandbox.ProvisionJob, error) error) *ProvisionWorker {
	w.finalize = f
	return w
}

func (w *ProvisionWorker) Work(ctx context.Context, job *river.Job[ProvisionArgs]) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = errors.New("provision worker panic")
			if w.finalize != nil && job.JobRow != nil && job.Attempt >= job.MaxAttempts {
				if finalizeErr := w.finalize(ctx, sandbox.ProvisionJob{SandboxID: job.Args.SandboxID, Generation: job.Args.Generation, ExecutionLane: string(job.Args.Lane)}, err); finalizeErr != nil {
					err = river.JobSnooze(time.Second)
					return
				}
				err = nil
			}
		}
	}()
	err = w.run(ctx, job.Args)
	if err != nil && w.finalize != nil && job.JobRow != nil && job.Attempt >= job.MaxAttempts {
		if finalizeErr := w.finalize(ctx, sandbox.ProvisionJob{SandboxID: job.Args.SandboxID, Generation: job.Args.Generation, ExecutionLane: string(job.Args.Lane)}, err); finalizeErr != nil {
			return river.JobSnooze(time.Second)
		}
		return nil
	}
	return err
}
func (w *ProvisionWorker) run(ctx context.Context, args ProvisionArgs) error {
	err := w.handle(ctx, sandbox.ProvisionJob{SandboxID: args.SandboxID, Generation: args.Generation, ExecutionLane: string(args.Lane)})
	if err == nil || errors.Is(err, sandbox.ErrDiscard) {
		return nil
	}
	var retry *sandbox.RetryAfterError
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

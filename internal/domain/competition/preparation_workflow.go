package competition

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

// PreparationWorkflowStore is deliberately narrower than the competition
// lifecycle store. A worker may be restarted at any point and must reload the
// current item before deciding which side effect is still required.
type PreparationWorkflowStore interface {
	GetPreparation(context.Context, string) (Preparation, error)
	UpdatePreparation(context.Context, Preparation, int64) error
	ListPreparationItems(context.Context, string) ([]PreparationItem, error)
	UpdatePreparationItem(context.Context, PreparationItem, int64) error
	AllocatePreparationReplacement(context.Context, PreparationItem, int64) (PreparationItem, error)
}

// PreparationItemRunner contains the provider-specific side effects. The
// runner must make Provision idempotent for (item ID, attempt); all other
// operations must be safe to repeat for the same sandbox generation.
type PreparationItemRunner interface {
	Provision(context.Context, PreparationItem) (sandboxID string, generation int64, err error)
	Initialize(context.Context, PreparationItem) error
	VerifyCanary(context.Context, PreparationItem) error
	VerifyServices(context.Context, PreparationItem) error
	VerifyNetwork(context.Context, PreparationItem) error
}

// PreparationItemRetirer is optional so adapters can add provider cleanup
// without coupling the domain workflow to Sysbox. Retire must be idempotent;
// replacement may be redelivered after a process restart.
type PreparationItemRetirer interface {
	Retire(context.Context, PreparationItem) error
}

var (
	ErrPreparationNotRunning   = errors.New("preparation is not running")
	ErrPreparationItemNotFound = errors.New("preparation item not found")
	ErrPreparationItemFailed   = errors.New("preparation item has failed; replacement required")
	ErrPreparationAttemptDone  = errors.New("preparation attempt is already superseded")
	ErrReplacementAttemptDone  = errors.New("replacement attempt is already terminal")
)

// DefaultStageTimeout bounds how long one item may stay in a single
// non-terminal stage while its dependency keeps asking to be retried. It must
// exceed the slowest legitimate stage: Ansible initialization alone is allowed
// up to 15 minutes.
const DefaultStageTimeout = 30 * time.Minute

// PreparationWorkflow advances one matrix item. It intentionally does not
// commit the competition itself; CommitPreparationReady remains the single
// atomic gate that creates all assignments after every item is ready.
type PreparationWorkflow struct {
	Store       PreparationWorkflowStore
	Runner      PreparationItemRunner
	Now         func() time.Time
	OnItemReady func(context.Context, string) error

	// StageTimeout ends a stage that never converges. Without it a permanently
	// broken dependency retries forever: the durable adapter snoozes a
	// RetryAfterError, and River's snooze decrements the attempt counter, so no
	// fixed retry budget can ever expire. Zero selects DefaultStageTimeout.
	StageTimeout time.Duration
}

func (w *PreparationWorkflow) now() time.Time {
	if w.Now != nil {
		return w.Now().UTC()
	}
	return time.Now().UTC()
}

func (w *PreparationWorkflow) stageTimeout() time.Duration {
	if w.StageTimeout > 0 {
		return w.StageTimeout
	}
	return DefaultStageTimeout
}

// RunItem resumes an item from its persisted stage. It is safe to invoke
// repeatedly, including after a process restart or a River redelivery.
func (w *PreparationWorkflow) RunItem(ctx context.Context, preparationID, itemID string) error {
	return w.runItem(ctx, "", preparationID, itemID, 0)
}

func (w *PreparationWorkflow) RunItemAttemptForCompetition(ctx context.Context, competitionID, preparationID, itemID string, attempt int) error {
	if attempt < 1 {
		return ErrInvalidPreparationItem
	}
	return w.runItem(ctx, competitionID, preparationID, itemID, attempt)
}

func (w *PreparationWorkflow) runItem(ctx context.Context, competitionID, preparationID, itemID string, targetAttempt int) error {
	if w == nil || w.Store == nil || w.Runner == nil || preparationID == "" || itemID == "" {
		return ErrInvalidPreparation
	}
	p, err := w.Store.GetPreparation(ctx, preparationID)
	if err != nil {
		return err
	}
	if competitionID != "" && p.CompetitionID != competitionID {
		return ErrVersionConflict
	}
	if p.State == PreparationPending {
		expected := p.Version
		if err := p.Start(w.now()); err != nil {
			return err
		}
		if err := w.Store.UpdatePreparation(ctx, p, expected); err != nil {
			return err
		}
	}
	if p.State != PreparationRunning {
		return ErrPreparationNotRunning
	}
	items, err := w.Store.ListPreparationItems(ctx, preparationID)
	if err != nil {
		return err
	}
	item, ok := findPreparationItem(items, itemID)
	if !ok {
		return ErrPreparationItemNotFound
	}
	if targetAttempt > 0 {
		if item.Attempt > targetAttempt {
			return ErrPreparationAttemptDone
		}
		if item.Attempt < targetAttempt {
			return ErrVersionConflict
		}
	}
	if item.Stage == StageReady && (item.SandboxID == "" || item.SandboxGeneration < 1) {
		return ErrInvalidPreparationItem
	}
	if err := w.resumeItem(ctx, item); err != nil {
		return err
	}
	if w.OnItemReady != nil {
		return w.OnItemReady(ctx, preparationID)
	}
	return nil
}

// ReplaceItem starts a new durable attempt for a failed item. It only changes
// the item intent; the following RunItem performs provisioning and can be
// safely redelivered. Previous sandbox attempts remain in the adapter's
// preparation_attempts history.
func (w *PreparationWorkflow) ReplaceItem(ctx context.Context, preparationID, itemID string) error {
	return w.replaceItem(ctx, "", preparationID, itemID)
}

func (w *PreparationWorkflow) ReplaceItemForCompetition(ctx context.Context, competitionID, preparationID, itemID string, targetAttempt int) error {
	return w.replaceItemAttempt(ctx, competitionID, preparationID, itemID, targetAttempt)
}

func (w *PreparationWorkflow) replaceItem(ctx context.Context, competitionID, preparationID, itemID string) error {
	return w.replaceItemAttempt(ctx, competitionID, preparationID, itemID, 0)
}

func (w *PreparationWorkflow) replaceItemAttempt(ctx context.Context, competitionID, preparationID, itemID string, targetAttempt int) error {
	if w == nil || w.Store == nil || preparationID == "" || itemID == "" {
		return ErrInvalidPreparation
	}
	p, err := w.Store.GetPreparation(ctx, preparationID)
	if err != nil {
		return err
	}
	if competitionID != "" && p.CompetitionID != competitionID {
		return ErrVersionConflict
	}
	if p.State != PreparationRunning {
		return ErrPreparationNotRunning
	}
	items, err := w.Store.ListPreparationItems(ctx, preparationID)
	if err != nil {
		return err
	}
	item, ok := findPreparationItem(items, itemID)
	if !ok {
		return ErrPreparationItemNotFound
	}
	if targetAttempt > 0 {
		if targetAttempt < 2 || item.Attempt > targetAttempt || (item.Attempt == targetAttempt && (item.Stage == StageFailed || item.Stage == StageReady)) {
			return ErrReplacementAttemptDone
		}
		if item.Attempt == targetAttempt {
			return nil
		}
		if item.Attempt != targetAttempt-1 {
			return ErrVersionConflict
		}
	}
	if item.Stage == StageReady || (item.Stage == StageProvisioning && item.Attempt > 1) {
		return nil
	}
	if item.Stage != StageFailed {
		return ErrPreparationItemFailed
	}
	if item.SandboxID != "" {
		retirer, ok := w.Runner.(PreparationItemRetirer)
		if !ok {
			return errors.New("preparation runner cannot retire failed sandbox")
		}
		if err := retirer.Retire(ctx, item); err != nil {
			return err
		}
	}
	_, err = w.Store.AllocatePreparationReplacement(ctx, item, item.Version)
	return err
}

func (w *PreparationWorkflow) resumeItem(ctx context.Context, item PreparationItem) error {
	if item.Stage == StageReady {
		return nil
	}
	if item.Stage == StageFailed {
		return ErrPreparationItemFailed
	}
	if item.SandboxID == "" || item.SandboxGeneration < 1 || item.Attempt < 1 {
		return ErrInvalidPreparationItem
	}
	// A crash between the side effect and the state write leaves the stage at
	// the previous value. Re-running the stage is intentional and requires the
	// provider adapter to converge on its durable identity.
	if item.Stage == StagePending || item.Stage == StageReplacing || item.Stage == StageProvisioning {
		if item.Stage != StageProvisioning {
			item.Stage = StageProvisioning
			if err := w.saveItem(ctx, &item); err != nil {
				return err
			}
		}
		sandboxID, generation, err := w.Runner.Provision(ctx, item)
		if err != nil {
			return w.retryOrFail(ctx, item, "provision", err)
		}
		if sandboxID != item.SandboxID || generation != item.SandboxGeneration {
			return w.fail(ctx, item, "provision_identity_mismatch", errors.New("provision observation returned mismatched sandbox identity"))
		}
		item.Stage = StageInitializing
		item.FailureClass = ""
		item.FailureMessage = ""
		if err := w.saveItem(ctx, &item); err != nil {
			return err
		}
	}
	if item.Stage == StageInitializing {
		if item.SandboxID == "" || item.SandboxGeneration < 1 {
			return w.fail(ctx, item, "sandbox_identity", errors.New("initialization requires sandbox identity"))
		}
		if err := w.Runner.Initialize(ctx, item); err != nil {
			return w.retryOrFail(ctx, item, "initialize", err)
		}
		item.Stage = StageVerifying
		if err := w.saveItem(ctx, &item); err != nil {
			return err
		}
	}
	if item.Stage == StageVerifying {
		if item.SandboxID == "" || item.SandboxGeneration < 1 {
			return w.fail(ctx, item, "sandbox_identity", errors.New("verification requires sandbox identity"))
		}
		checks := []struct {
			name string
			fn   func(context.Context, PreparationItem) error
		}{
			{"canary", w.Runner.VerifyCanary},
			{"service", w.Runner.VerifyServices},
			{"network", w.Runner.VerifyNetwork},
		}
		for _, check := range checks {
			if err := check.fn(ctx, item); err != nil {
				return w.retryOrFail(ctx, item, check.name, err)
			}
		}
		item.Stage = StageReady
		if err := w.saveItem(ctx, &item); err != nil {
			return err
		}
	}
	if item.Stage != StageReady {
		return fmt.Errorf("unsupported preparation stage %q", item.Stage)
	}
	return nil
}

func retryablePreparationError(err error) bool {
	var retry *sandbox.RetryAfterError
	return errors.As(err, &retry) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// retryOrFail decides whether a stage may be attempted again. A retryable
// dependency error becomes a terminal failure once the item has spent longer
// than StageTimeout in its current stage.
//
// item.UpdatedAt is the stage entry time: the workflow writes the item only on
// a stage transition, so it does not advance while one stage is being retried.
//
// context.Canceled is exempt. It means this process is shutting down, not that
// the dependency is unhealthy, so the item keeps its stage and the durable
// adapter re-delivers the job. Without that exemption a rolling restart would
// mark healthy items failed.
func (w *PreparationWorkflow) retryOrFail(ctx context.Context, item PreparationItem, class string, cause error) error {
	if !retryablePreparationError(cause) {
		return w.fail(ctx, item, class, cause)
	}
	if errors.Is(cause, context.Canceled) {
		return cause
	}
	timeout := w.stageTimeout()
	if !item.UpdatedAt.IsZero() && w.now().Sub(item.UpdatedAt) > timeout {
		return w.fail(ctx, item, class+"_timeout", fmt.Errorf("stage %q did not converge within %s: %w", item.Stage, timeout, cause))
	}
	slog.Warn("preparation stage is still converging",
		"preparation_id", item.PreparationID, "item_id", item.ID, "stage", item.Stage,
		"attempt", item.Attempt, "class", class,
		"stage_age", w.now().Sub(item.UpdatedAt).Truncate(time.Second), "stage_timeout", timeout,
		"cause", cause)
	return cause
}

func (w *PreparationWorkflow) fail(ctx context.Context, item PreparationItem, class string, cause error) error {
	slog.Warn("preparation item failed",
		"preparation_id", item.PreparationID, "item_id", item.ID, "stage", item.Stage,
		"attempt", item.Attempt, "sandbox_id", item.SandboxID, "class", class, "cause", cause)
	item.Stage = StageFailed
	item.FailureClass = class
	item.FailureMessage = cause.Error()
	if err := w.saveItem(ctx, &item); err != nil {
		// The cause is only reachable through this log line: the caller receives
		// the save error so the durable adapter retries the write.
		slog.Error("could not record preparation failure",
			"preparation_id", item.PreparationID, "item_id", item.ID,
			"class", class, "cause", cause, "error", err)
		return err
	}
	return cause
}

func (w *PreparationWorkflow) saveItem(ctx context.Context, item *PreparationItem) error {
	if item == nil {
		return ErrInvalidPreparationItem
	}
	expected := item.Version
	item.UpdatedAt = w.now()
	item.Version++
	return w.Store.UpdatePreparationItem(ctx, *item, expected)
}

func findPreparationItem(items []PreparationItem, id string) (PreparationItem, bool) {
	for _, item := range items {
		if item.ID == id {
			return item, true
		}
	}
	return PreparationItem{}, false
}

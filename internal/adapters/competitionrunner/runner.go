package competitionrunner

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

type Store interface {
	GetSandbox(context.Context, string) (sandbox.Sandbox, error)
	RequestDestroy(context.Context, string, bool) (sandbox.Sandbox, error)
}

type ScenarioVerifier interface {
	VerifyServices(context.Context, string, int64) error
	VerifyNetwork(context.Context, string, int64) error
}

// Runner maps each frozen Team/Challenge matrix item to one deterministic
// Sandbox instance and observes the existing generic Sandbox workflow. It does
// not execute Sysbox or Ansible itself.
type Runner struct {
	Store    Store
	Verifier ScenarioVerifier
	Retry    time.Duration
}

func (r *Runner) Provision(ctx context.Context, item competition.PreparationItem) (string, int64, error) {
	if r == nil || r.Store == nil {
		return "", 0, errors.New("competition preparation runner unavailable")
	}
	if item.PreparationID == "" || item.TeamID == "" || item.ChallengeID == "" || item.SandboxID == "" || item.SandboxGeneration < 1 || item.Attempt < 1 {
		return "", 0, competition.ErrInvalidPreparationItem
	}
	box, err := r.Store.GetSandbox(ctx, item.SandboxID)
	if err != nil {
		return "", 0, err
	}
	if box.Generation() != item.SandboxGeneration {
		return "", 0, sandbox.ErrGenerationMismatch
	}
	return box.ID(), box.Generation(), nil
}

func (r *Runner) Initialize(ctx context.Context, item competition.PreparationItem) error {
	return r.requireReady(ctx, item)
}
func (r *Runner) VerifyCanary(ctx context.Context, item competition.PreparationItem) error {
	return r.requireReady(ctx, item)
}
func (r *Runner) VerifyServices(ctx context.Context, item competition.PreparationItem) error {
	return r.verify(ctx, item, func(ctx context.Context, sandboxID string, generation int64) error {
		return r.Verifier.VerifyServices(ctx, sandboxID, generation)
	})
}
func (r *Runner) VerifyNetwork(ctx context.Context, item competition.PreparationItem) error {
	return r.verify(ctx, item, func(ctx context.Context, sandboxID string, generation int64) error {
		return r.Verifier.VerifyNetwork(ctx, sandboxID, generation)
	})
}

func (r *Runner) verify(ctx context.Context, item competition.PreparationItem, run func(context.Context, string, int64) error) error {
	if r == nil || r.Store == nil || r.Verifier == nil || run == nil {
		return errors.New("competition scenario verifier unavailable")
	}
	if item.SandboxID == "" || item.SandboxGeneration < 1 {
		return competition.ErrInvalidPreparationItem
	}
	if err := r.requireReady(ctx, item); err != nil {
		return err
	}
	return run(ctx, item.SandboxID, item.SandboxGeneration)
}

func (r *Runner) Retire(ctx context.Context, item competition.PreparationItem) error {
	if item.SandboxID == "" {
		return nil
	}
	box, err := r.Store.GetSandbox(ctx, item.SandboxID)
	if err != nil {
		if errors.Is(err, sandbox.ErrNotFound) {
			return nil
		}
		return err
	}
	if box.State() == sandbox.SandboxDestroyed || box.State() == sandbox.SandboxDestroying {
		if box.State() == sandbox.SandboxDestroyed {
			return nil
		}
		return &sandbox.RetryAfterError{After: r.retryAfter(), Cause: fmt.Errorf("sandbox %s cleanup is %s", box.ID(), box.State())}
	}
	_, err = r.Store.RequestDestroy(ctx, item.SandboxID, box.State() == sandbox.SandboxDestroyFailed)
	if err != nil {
		return err
	}
	return &sandbox.RetryAfterError{After: r.retryAfter(), Cause: fmt.Errorf("sandbox %s cleanup requested", box.ID())}
}

func (r *Runner) requireReady(ctx context.Context, item competition.PreparationItem) error {
	box, err := r.Store.GetSandbox(ctx, item.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != item.SandboxGeneration {
		return sandbox.ErrGenerationMismatch
	}
	if box.State() == sandbox.SandboxReady {
		return nil
	}
	switch box.State() {
	case sandbox.SandboxQuarantined, sandbox.SandboxDestroyFailed, sandbox.SandboxDestroyed:
		return fmt.Errorf("sandbox %s reached %s", box.ID(), box.State())
	}
	return &sandbox.RetryAfterError{After: r.retryAfter(), Cause: fmt.Errorf("sandbox %s is %s", box.ID(), box.State())}
}

func (r *Runner) retryAfter() time.Duration {
	if r.Retry > 0 {
		return r.Retry
	}
	return time.Second
}

var _ competition.PreparationItemRunner = (*Runner)(nil)
var _ competition.PreparationItemRetirer = (*Runner)(nil)

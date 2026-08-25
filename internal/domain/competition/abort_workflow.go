package competition

import (
	"context"
	"errors"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

const (
	AbortBlockGenerationMismatch = "generation_mismatch"
	AbortBlockDestroyFailed      = "destroy_failed"
	AbortBlockAmbiguousOwnership = "ambiguous_legacy_ownership"
)

type PreparationAbortStore interface {
	GetPreparationAbortOperation(context.Context, string) (PreparationAbortOperation, error)
	ListPreparationCleanupTargets(context.Context, string) ([]PreparationCleanupTarget, error)
	ObservePreparationCleanupTarget(context.Context, PreparationCleanupTarget) (PreparationCleanupObservation, error)
	ListPreparationCleanupGeneratedValueIDs(context.Context, PreparationCleanupTarget) ([]string, error)
	MarkPreparationCleanupTargetCleaning(context.Context, string, int64, time.Time) error
	MarkPreparationCleanupTargetCleaned(context.Context, string, time.Time) error
	BlockPreparationCleanupTarget(context.Context, string, string, string, time.Time) error
	CompletePreparationAbort(context.Context, string, time.Time) (AbortPreparationResult, error)
}

type GeneratedValueRetirer interface {
	Retire(context.Context, string) error
}

type IngressCleanupObserver interface {
	ObserveCleanupLease(context.Context, string) (peerPresent bool, rulesPresent bool, err error)
}

type PreparationAbortCoordinator struct {
	Store      PreparationAbortStore
	Destroyer  sandbox.SandboxDestroyRequestStore
	Values     GeneratedValueRetirer
	Ingress    IngressCleanupObserver
	Now        func() time.Time
	RetryAfter time.Duration
}

func (c *PreparationAbortCoordinator) Run(ctx context.Context, operationID string) error {
	if c == nil || c.Store == nil || c.Destroyer == nil || operationID == "" {
		return ErrInvalidAbortRequest
	}
	operation, err := c.Store.GetPreparationAbortOperation(ctx, operationID)
	if err != nil {
		return err
	}
	if operation.State == PreparationAbortDone || operation.State == PreparationAbortBlocked {
		return nil
	}
	if operation.State != PreparationAbortRunning {
		return ErrInvalidAbortRequest
	}
	targets, err := c.Store.ListPreparationCleanupTargets(ctx, operationID)
	if err != nil {
		return err
	}
	if len(targets) != operation.TargetCount || len(targets) == 0 {
		return c.blockMissingTarget(ctx, targets)
	}
	for _, target := range targets {
		switch target.State {
		case CleanupTargetCleaned:
			continue
		case CleanupTargetBlocked:
			return nil
		case CleanupTargetPending, CleanupTargetCleaning:
		default:
			return ErrInvalidAbortRequest
		}
		observation, err := c.Store.ObservePreparationCleanupTarget(ctx, target)
		if err != nil {
			return err
		}
		if target.State == CleanupTargetPending {
			if done, err := c.startTarget(ctx, target, observation); done || err != nil {
				return err
			}
			return c.retry("sandbox destroy requested")
		}
		if done, err := c.finishTarget(ctx, target, observation); err != nil {
			return err
		} else if !done {
			return c.retry("sandbox cleanup evidence is pending")
		}
	}
	_, err = c.Store.CompletePreparationAbort(ctx, operationID, c.now())
	return err
}

func (c *PreparationAbortCoordinator) startTarget(ctx context.Context, target PreparationCleanupTarget, observation PreparationCleanupObservation) (bool, error) {
	if !observation.SandboxExists {
		if observation.SandboxProvedAbsent && cleanupResidueGone(observation) {
			gone, err := c.ingressResidueGone(ctx, target)
			if err != nil || !gone {
				return false, err
			}
			return true, c.Store.MarkPreparationCleanupTargetCleaned(ctx, target.ID, c.now())
		}
		return true, c.Store.BlockPreparationCleanupTarget(ctx, target.ID, AbortBlockAmbiguousOwnership, "sandbox ownership could not be proved absent", c.now())
	}
	if observation.SandboxState == sandbox.SandboxDestroyFailed {
		if target.RetryDestroy {
			box, err := c.Destroyer.RequestDestroy(ctx, target.SandboxID, true)
			if err != nil {
				return false, err
			}
			if box.ID() != target.SandboxID || box.Generation() != observation.SandboxGeneration+1 || box.State() != sandbox.SandboxDestroying {
				return true, c.Store.BlockPreparationCleanupTarget(ctx, target.ID, AbortBlockGenerationMismatch, "destroy retry returned an unexpected generation", c.now())
			}
			return false, c.Store.MarkPreparationCleanupTargetCleaning(ctx, target.ID, box.Generation(), c.now())
		}
		return true, c.Store.BlockPreparationCleanupTarget(ctx, target.ID, AbortBlockDestroyFailed, "sandbox destroy requires explicit retry", c.now())
	}
	if observation.SandboxGeneration != target.SandboxGeneration {
		if observation.SandboxGeneration == target.SandboxGeneration+1 && (observation.SandboxState == sandbox.SandboxDestroying || observation.SandboxState == sandbox.SandboxDestroyed) {
			return false, c.Store.MarkPreparationCleanupTargetCleaning(ctx, target.ID, observation.SandboxGeneration, c.now())
		}
		return true, c.Store.BlockPreparationCleanupTarget(ctx, target.ID, AbortBlockGenerationMismatch, "sandbox generation does not match cleanup ownership", c.now())
	}
	box, err := c.Destroyer.RequestDestroy(ctx, target.SandboxID, false)
	if err != nil {
		return false, err
	}
	if box.ID() != target.SandboxID || box.Generation() != target.SandboxGeneration+1 || (box.State() != sandbox.SandboxDestroying && box.State() != sandbox.SandboxDestroyed) {
		return true, c.Store.BlockPreparationCleanupTarget(ctx, target.ID, AbortBlockGenerationMismatch, "destroy transition returned an unexpected generation", c.now())
	}
	return false, c.Store.MarkPreparationCleanupTargetCleaning(ctx, target.ID, box.Generation(), c.now())
}

func (c *PreparationAbortCoordinator) finishTarget(ctx context.Context, target PreparationCleanupTarget, observation PreparationCleanupObservation) (bool, error) {
	if !observation.SandboxExists {
		if observation.SandboxProvedAbsent && cleanupResidueGone(observation) {
			gone, err := c.ingressResidueGone(ctx, target)
			if err != nil || !gone {
				return false, err
			}
			return true, c.Store.MarkPreparationCleanupTargetCleaned(ctx, target.ID, c.now())
		}
		return true, c.Store.BlockPreparationCleanupTarget(ctx, target.ID, AbortBlockAmbiguousOwnership, "sandbox ownership could not be proved absent", c.now())
	}
	if target.DestroyGeneration < 1 || observation.SandboxGeneration != target.DestroyGeneration {
		return true, c.Store.BlockPreparationCleanupTarget(ctx, target.ID, AbortBlockGenerationMismatch, "sandbox generation changed during cleanup", c.now())
	}
	if observation.SandboxState == sandbox.SandboxDestroyFailed {
		return true, c.Store.BlockPreparationCleanupTarget(ctx, target.ID, AbortBlockDestroyFailed, "sandbox destroy requires explicit retry", c.now())
	}
	if observation.SandboxState != sandbox.SandboxDestroyed || !observation.NetworkReleased || !observation.AccessTerminal || !observation.ProfilesDeleted {
		return false, nil
	}
	if gone, err := c.ingressResidueGone(ctx, target); err != nil || !gone {
		return false, err
	}
	if !observation.GeneratedValuesRetired {
		if c.Values == nil {
			return false, errors.New("generated value cleanup is unavailable")
		}
		ids, err := c.Store.ListPreparationCleanupGeneratedValueIDs(ctx, target)
		if err != nil {
			return false, err
		}
		for _, id := range ids {
			if err := c.Values.Retire(ctx, id); err != nil {
				return false, err
			}
		}
		return false, nil
	}
	return true, c.Store.MarkPreparationCleanupTargetCleaned(ctx, target.ID, c.now())
}

func (c *PreparationAbortCoordinator) ingressResidueGone(ctx context.Context, target PreparationCleanupTarget) (bool, error) {
	if c.Ingress == nil {
		return false, errors.New("ingress cleanup evidence is unavailable")
	}
	lister, ok := c.Store.(interface {
		ListPreparationCleanupAccessLeaseIDs(context.Context, PreparationCleanupTarget) ([]string, error)
	})
	if !ok {
		return false, errors.New("ingress cleanup lease evidence is unavailable")
	}
	leaseIDs, err := lister.ListPreparationCleanupAccessLeaseIDs(ctx, target)
	if err != nil {
		return false, err
	}
	for _, leaseID := range leaseIDs {
		peerPresent, rulesPresent, err := c.Ingress.ObserveCleanupLease(ctx, leaseID)
		if err != nil {
			return false, err
		}
		if peerPresent || rulesPresent {
			return false, nil
		}
	}
	return true, nil
}

func (c *PreparationAbortCoordinator) blockMissingTarget(ctx context.Context, targets []PreparationCleanupTarget) error {
	if len(targets) == 0 {
		return ErrInvalidAbortRequest
	}
	for _, target := range targets {
		if target.State != CleanupTargetCleaned {
			return c.Store.BlockPreparationCleanupTarget(ctx, target.ID, AbortBlockAmbiguousOwnership, "preparation cleanup ownership is incomplete", c.now())
		}
	}
	return ErrInvalidAbortRequest
}

func cleanupResidueGone(observation PreparationCleanupObservation) bool {
	return observation.NetworkReleased && observation.AccessTerminal && observation.ProfilesDeleted && observation.GeneratedValuesRetired
}

func (c *PreparationAbortCoordinator) retry(message string) error {
	after := c.RetryAfter
	if after <= 0 {
		after = time.Second
	}
	return &sandbox.RetryAfterError{After: after, Cause: errors.New(message)}
}

func (c *PreparationAbortCoordinator) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

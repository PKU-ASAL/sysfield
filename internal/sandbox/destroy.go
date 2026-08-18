package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

type Destroyer struct {
	store      SandboxProviderWorkflowStore
	leases     NetworkLeaseRepository
	provider   SandboxDestroyer
	retryAfter time.Duration
	access     SandboxAccessRevoker
}

type SandboxAccessRevoker interface {
	RevokeSandboxAccess(context.Context, string, int64) error
}

func NewDestroyer(store SandboxProviderWorkflowStore, leases NetworkLeaseRepository, provider SandboxDestroyer) *Destroyer {
	return &Destroyer{store: store, leases: leases, provider: provider, retryAfter: time.Second}
}
func (d *Destroyer) WithAccessRevoker(access SandboxAccessRevoker) *Destroyer {
	d.access = access
	return d
}
func (d *Destroyer) Handle(ctx context.Context, job DestroyJob) error {
	return d.store.WithProviderMutationLock(ctx, job.SandboxID, func(lockCtx context.Context) error {
		return d.handle(lockCtx, job)
	})
}

func (d *Destroyer) handle(ctx context.Context, job DestroyJob) error {
	box, err := d.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation {
		return ErrDiscard
	}
	if box.State() == SandboxDestroyed {
		return nil
	}
	if box.State() != SandboxDestroying {
		return ErrDiscard
	}
	if d.access != nil {
		leaseGeneration := job.LeaseGeneration
		if leaseGeneration < 1 {
			leaseGeneration = box.Generation() - 1
		}
		if err := d.access.RevokeSandboxAccess(ctx, box.ID(), leaseGeneration); err != nil {
			return err
		}
	}
	if !box.ProviderCleanupRequired() {
		return fmt.Errorf("sandbox %q has no durable provider identity; refusing unproven cleanup", box.ID())
	}
	if d.provider == nil {
		return errors.New("sandbox destroy provider unavailable")
	}
	op := box.ProviderOperation()
	if op.ExternalID == "" || !strings.HasPrefix(op.ExternalID, "destroy:") {
		op, err = d.provider.PrepareDestroy(DestroyRequest{SandboxID: box.ID(), ProviderHandle: box.ProviderHandle(), Generation: job.Generation})
		if err != nil {
			return err
		}
		if !usableProviderOperation(op) || !strings.HasPrefix(op.ExternalID, "destroy:") {
			return ErrInvalidProviderOperation
		}
		if e := d.persistOperation(ctx, box, op); e != nil {
			return e
		}
		return &RetryAfterError{After: d.retryAfter, Cause: errors.New("destroy operation prepared")}
	}
	if op.Status == OperationPending || op.Status == OperationRunning {
		observed, observeErr := d.providerObserve(ctx, op)
		if observed.ExternalID != "" && !sameOperation(op, observed) {
			if e := d.persistOperation(ctx, box, observed); e != nil {
				return e
			}
			op = observed
		}
		if observeErr != nil {
			return observeErr
		}
		if op.Status == OperationFailed {
			return errors.New(op.Error)
		}
		if op.Status != OperationSucceeded {
			return &RetryAfterError{After: d.retryAfter, Cause: errors.New("destroy operation not complete")}
		}
	}
	return d.complete(ctx, box, job)
}

func (d *Destroyer) complete(ctx context.Context, box Sandbox, job DestroyJob) error {
	leaseGeneration := job.LeaseGeneration
	if leaseGeneration < 1 {
		leaseGeneration = job.Generation - 1
	}
	if _, err := d.leases.ReleaseNetworkLease(ctx, box.ID(), leaseGeneration, time.Now().UTC(), 10*time.Minute); err != nil {
		return err
	}
	expected := box.Version()
	if err := box.MarkDestroyed(job.Generation); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": job.Generation})
	if err := d.store.UpdateSandboxWithEvent(ctx, box, expected, EventSandboxDestroyed, payload); err != nil {
		return err
	}
	return nil
}
func (d *Destroyer) providerObserve(ctx context.Context, op ProviderOperation) (ProviderOperation, error) {
	// SandboxProvider's observation method is intentionally shared by provision and destroy operations.
	p, ok := d.provider.(interface {
		ObserveOperation(context.Context, ProviderOperation) (ProviderOperation, error)
	})
	if !ok {
		return op, fmt.Errorf("destroy provider cannot observe operations")
	}
	return p.ObserveOperation(ctx, op)
}
func (d *Destroyer) persistOperation(ctx context.Context, box Sandbox, op ProviderOperation) error {
	expected := box.Version()
	if err := box.MarkProviderRun(op); err != nil {
		return err
	}
	return d.store.UpdateSandbox(ctx, box, expected)
}
func (d *Destroyer) FinalizeFailure(ctx context.Context, job DestroyJob, cause error) error {
	box, err := d.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation || box.State() != SandboxDestroying {
		return nil
	}
	expected := box.Version()
	reason := "destroy job exhausted retries"
	if cause != nil {
		reason += ": " + cause.Error()
	}
	if err := box.MarkDestroyFailed(job.Generation, reason); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": job.Generation, "error": reason})
	return d.store.UpdateSandboxWithEvent(ctx, box, expected, EventSandboxDestroyFailed, payload)
}

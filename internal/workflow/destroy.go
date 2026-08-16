package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/core"
	"strings"
	"time"
)

type Destroyer struct {
	store        core.SandboxWorkflowStore
	leases       core.NetworkLeaseRepository
	provider     core.SandboxDestroyer
	retryAfter   time.Duration
	access       core.AccessLeaseRepository
	accessHelper interface {
		Revoke(context.Context, string) (core.AccessLease, error)
	}
}

func NewDestroyer(store core.SandboxWorkflowStore, leases core.NetworkLeaseRepository, provider core.SandboxDestroyer) *Destroyer {
	return &Destroyer{store: store, leases: leases, provider: provider, retryAfter: time.Second}
}
func (d *Destroyer) WithAccessLeases(access core.AccessLeaseRepository) *Destroyer {
	d.access = access
	return d
}
func (d *Destroyer) WithAccessHelper(helper interface {
	Revoke(context.Context, string) (core.AccessLease, error)
}) *Destroyer {
	d.accessHelper = helper
	return d
}
func (d *Destroyer) Handle(ctx context.Context, job core.DestroyJob) error {
	release := sandboxExecutionLocks.acquire(job.SandboxID)
	defer release()
	box, err := d.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation {
		return ErrDiscard
	}
	if box.State() == core.SandboxDestroyed {
		return nil
	}
	if box.State() != core.SandboxDestroying {
		return ErrDiscard
	}
	if d.access != nil && d.accessHelper != nil {
		leaseGeneration := job.LeaseGeneration
		if leaseGeneration < 1 {
			leaseGeneration = box.Generation() - 1
		}
		leases, listErr := d.access.ListAccessLeasesForSandbox(ctx, box.ID(), leaseGeneration)
		if listErr != nil {
			return listErr
		}
		for _, lease := range leases {
			if lease.State() == core.AccessActive || lease.State() == core.AccessConfiguring || lease.State() == core.AccessRevoking {
				if _, revokeErr := d.accessHelper.Revoke(ctx, lease.ID()); revokeErr != nil {
					return revokeErr
				}
			}
		}
	}
	if d.provider == nil {
		return errors.New("sandbox destroy provider unavailable")
	}
	op := box.ProviderOperation()
	if op.ExternalID == "" || !strings.HasPrefix(op.ExternalID, "destroy:") {
		op, err = d.provider.Destroy(ctx, core.DestroyRequest{SandboxID: box.ID(), ProviderHandle: box.ProviderHandle(), Generation: job.Generation})
		if op.ExternalID != "" {
			if e := d.persistOperation(ctx, box, op); e != nil {
				return e
			}
		}
		if err != nil {
			return err
		}
		return &RetryAfterError{After: d.retryAfter, Cause: errors.New("destroy operation started")}
	}
	if op.Status == core.OperationPending || op.Status == core.OperationRunning {
		observed, observeErr := d.providerObserve(ctx, op)
		if observed.ExternalID != "" && (observed.Status != op.Status || observed.Error != op.Error) {
			if e := d.persistOperation(ctx, box, observed); e != nil {
				return e
			}
			op = observed
		}
		if observeErr != nil {
			return observeErr
		}
		if op.Status == core.OperationFailed {
			return errors.New(op.Error)
		}
		if op.Status != core.OperationSucceeded {
			return &RetryAfterError{After: d.retryAfter, Cause: errors.New("destroy operation not complete")}
		}
	}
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
	if err := d.store.UpdateSandboxWithEvent(ctx, box, expected, core.EventSandboxDestroyed, payload); err != nil {
		return err
	}
	return nil
}
func (d *Destroyer) providerObserve(ctx context.Context, op core.ProviderOperation) (core.ProviderOperation, error) {
	// SandboxProvider's observation method is intentionally shared by provision and destroy operations.
	p, ok := d.provider.(interface {
		ObserveOperation(context.Context, core.ProviderOperation) (core.ProviderOperation, error)
	})
	if !ok {
		return op, fmt.Errorf("destroy provider cannot observe operations")
	}
	return p.ObserveOperation(ctx, op)
}
func (d *Destroyer) persistOperation(ctx context.Context, box core.Sandbox, op core.ProviderOperation) error {
	expected := box.Version()
	if err := box.MarkProviderRun(op); err != nil {
		return err
	}
	return d.store.UpdateSandbox(ctx, box, expected)
}
func (d *Destroyer) FinalizeFailure(ctx context.Context, job core.DestroyJob, cause error) error {
	box, err := d.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation || box.State() != core.SandboxDestroying {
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
	return d.store.UpdateSandboxWithEvent(ctx, box, expected, core.EventSandboxDestroyFailed, payload)
}

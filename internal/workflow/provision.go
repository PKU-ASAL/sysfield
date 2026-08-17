package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
)

var sandboxExecutionLocks keyedLocks

type keyedLocks struct {
	mu      sync.Mutex
	entries map[string]*lockEntry
}
type lockEntry struct {
	mu   sync.Mutex
	refs int
}

func (k *keyedLocks) acquire(key string) func() {
	k.mu.Lock()
	if k.entries == nil {
		k.entries = map[string]*lockEntry{}
	}
	e := k.entries[key]
	if e == nil {
		e = &lockEntry{}
		k.entries[key] = e
	}
	e.refs++
	k.mu.Unlock()
	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		k.mu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(k.entries, key)
		}
		k.mu.Unlock()
	}
}

var (
	ErrRetry   = errors.New("workflow step should be retried")
	ErrDiscard = errors.New("workflow job is terminal")
)

type RetryAfterError struct {
	After time.Duration
	Cause error
}

func (e *RetryAfterError) Error() string { return fmt.Sprintf("retry after %s: %v", e.After, e.Cause) }
func (e *RetryAfterError) Unwrap() error { return ErrRetry }

type Provisioner struct {
	revisions  core.ScenarioRepository
	store      core.SandboxWorkflowStore
	leases     core.NetworkLeaseRepository
	provider   core.SandboxProvider
	retryAfter time.Duration
}

func NewProvisioner(revisions core.ScenarioRepository, store core.SandboxWorkflowStore, leases core.NetworkLeaseRepository, provider core.SandboxProvider) *Provisioner {
	return &Provisioner{revisions: revisions, store: store, leases: leases, provider: provider, retryAfter: time.Second}
}

func (p *Provisioner) WithRetryAfter(delay time.Duration) *Provisioner {
	if delay > 0 {
		p.retryAfter = delay
	}
	return p
}

func (p *Provisioner) Handle(ctx context.Context, job core.ProvisionJob) error {
	release := sandboxExecutionLocks.acquire(job.SandboxID)
	defer release()
	return p.handle(ctx, job)
}

func (p *Provisioner) handle(ctx context.Context, job core.ProvisionJob) error {
	box, err := p.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation {
		return ErrDiscard
	}
	switch box.State() {
	case core.SandboxInitializing, core.SandboxVerifying, core.SandboxReady, core.SandboxQuarantined:
		return nil
	case core.SandboxPending:
		expected := box.Version()
		if err := box.MarkProvisioning(); err != nil {
			return err
		}
		if err := p.persistOrConverge(ctx, box, expected); err != nil {
			return err
		}
		return &RetryAfterError{After: p.retryAfter, Cause: errors.New("sandbox entered provisioning")}
	case core.SandboxProvisioning:
	default:
		return ErrDiscard
	}

	operation := box.ProviderOperation()
	if operation.ExternalID == "" {
		revision, err := p.revisions.GetRevision(ctx, box.RevisionID())
		if err != nil {
			return err
		}
		lease, leaseErr := p.leases.GetNetworkLease(ctx, box.ID(), box.Generation())
		if leaseErr != nil {
			return p.quarantine(ctx, box.ID(), fmt.Sprintf("network lease unavailable: %v", leaseErr))
		}
		leaseSnapshot := lease.Snapshot()
		if leaseSnapshot.State != core.NetworkLeaseActive {
			return p.quarantine(ctx, box.ID(), "network lease is not active")
		}
		subnet := leaseSnapshot.SubnetCIDR
		if !subnet.IsValid() || subnet.Addr().Is6() || subnet.Bits() != 24 {
			return p.quarantine(ctx, box.ID(), "network lease has invalid IPv4 /24 subnet")
		}
		revision, err = RenderInstanceRevision(revision, subnet)
		if err != nil {
			return p.quarantine(ctx, box.ID(), err.Error())
		}
		returned, providerErr := p.provider.Provision(ctx, core.ProvisionRequest{SandboxID: box.ID(), Revision: revision, Generation: box.Generation()})
		if returned.ExternalID != "" {
			if err := p.persistOperation(ctx, box, returned); err != nil {
				return err
			}
		}
		if errors.Is(providerErr, core.ErrAmbiguousOperation) && !usableProviderOperation(returned) {
			return p.quarantine(ctx, box.ID(), "ambiguous result did not include a stable provider operation with usable handle")
		}
		return p.classifyProviderError(ctx, box.ID(), providerErr, "provision failed")
	}

	if operation.Status == core.OperationPending || operation.Status == core.OperationRunning {
		observed, providerErr := p.provider.ObserveOperation(ctx, operation)
		if errors.Is(providerErr, core.ErrProviderOperationNotFound) {
			if err := p.clearPendingOperation(ctx, box); err != nil {
				return err
			}
			return &RetryAfterError{After: p.retryAfter, Cause: providerErr}
		}
		if observed.ExternalID != "" && !sameOperation(operation, observed) {
			if err := p.persistOperation(ctx, box, observed); err != nil {
				return err
			}
			operation = observed
		}
		if providerErr != nil {
			return p.classifyProviderError(ctx, box.ID(), providerErr, "observe failed")
		}
		if operation.Status == core.OperationFailed {
			return p.quarantine(ctx, box.ID(), operation.Error)
		}
		return &RetryAfterError{After: p.retryAfter, Cause: errors.New("provider operation not complete")}
	}
	if operation.Status == core.OperationFailed {
		return p.quarantine(ctx, box.ID(), operation.Error)
	}

	health, providerErr := p.provider.Health(ctx, operation.Handle)
	if providerErr != nil {
		return p.classifyProviderError(ctx, box.ID(), providerErr, "health check failed")
	}
	if health.Status == core.HealthUnknown {
		return &RetryAfterError{After: p.retryAfter, Cause: core.ErrUnhealthySandbox}
	}
	if health.Status != core.HealthHealthy {
		return p.quarantine(ctx, box.ID(), health.Details)
	}
	expected := box.Version()
	if err := box.MarkInitializing(health, job.Generation); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "health": health.Status})
	jobPayload, _ := json.Marshal(core.InitializationJob{SandboxID: box.ID(), Generation: box.Generation()})
	intent := core.JobIntent{Key: fmt.Sprintf("initialize:%s:%d", box.ID(), box.Generation()), Type: "initialize_sandbox", Payload: jobPayload}
	if err := p.store.UpdateSandboxWithEventAndJobIntent(ctx, box, expected, core.EventSandboxInitializing, payload, intent); err != nil {
		if errors.Is(err, core.ErrConflict) {
			return p.convergedFinal(ctx, box.ID(), core.SandboxInitializing)
		}
		return err
	}
	return nil
}

func (p *Provisioner) clearPendingOperation(ctx context.Context, box core.Sandbox) error {
	expected := box.Version()
	if err := box.ClearPendingProviderOperationForRetry(); err != nil {
		return err
	}
	if err := p.store.UpdateSandbox(ctx, box, expected); err != nil {
		if errors.Is(err, core.ErrConflict) {
			current, loadErr := p.store.GetSandbox(ctx, box.ID())
			if loadErr == nil && current.ProviderOperation().ExternalID == "" {
				return nil
			}
		}
		return err
	}
	return nil
}

func (p *Provisioner) FinalizeFailure(ctx context.Context, job core.ProvisionJob, cause error) error {
	box, err := p.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation || box.State() == core.SandboxReady || box.State() == core.SandboxQuarantined {
		return nil
	}
	reason := "provision job exhausted retries"
	if cause != nil {
		reason += ": " + cause.Error()
	}
	err = p.quarantine(ctx, job.SandboxID, reason)
	if errors.Is(err, ErrDiscard) {
		return nil
	}
	return err
}

func (p *Provisioner) persistOperation(ctx context.Context, box core.Sandbox, operation core.ProviderOperation) error {
	expected := box.Version()
	if err := box.MarkProviderRun(operation); err != nil {
		return err
	}
	if err := p.store.UpdateSandbox(ctx, box, expected); err != nil {
		if errors.Is(err, core.ErrConflict) {
			current, loadErr := p.store.GetSandbox(ctx, box.ID())
			if loadErr == nil && sameOperation(current.ProviderOperation(), operation) {
				return nil
			}
		}
		return err
	}
	return nil
}

func (p *Provisioner) persistOrConverge(ctx context.Context, box core.Sandbox, expected int64) error {
	if err := p.store.UpdateSandbox(ctx, box, expected); err != nil {
		if errors.Is(err, core.ErrConflict) {
			current, loadErr := p.store.GetSandbox(ctx, box.ID())
			if loadErr == nil && current.State() != core.SandboxPending {
				return nil
			}
		}
		return err
	}
	return nil
}

func (p *Provisioner) classifyProviderError(ctx context.Context, sandboxID string, err error, fallback string) error {
	if err == nil || errors.Is(err, core.ErrAmbiguousOperation) || errors.Is(err, core.ErrProviderTransient) {
		return &RetryAfterError{After: p.retryAfter, Cause: errOr(err, fallback)}
	}
	if errors.Is(err, core.ErrProviderPermanent) {
		return p.quarantine(ctx, sandboxID, err.Error())
	}
	return err
}

func (p *Provisioner) quarantine(ctx context.Context, sandboxID, reason string) error {
	if reason == "" {
		reason = "provider operation failed"
	}
	box, err := p.store.GetSandbox(ctx, sandboxID)
	if err != nil {
		return err
	}
	if box.State() == core.SandboxQuarantined {
		return ErrDiscard
	}
	expected := box.Version()
	if err := box.Quarantine(reason); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "reason": reason})
	if err := p.store.UpdateSandboxWithEvent(ctx, box, expected, core.EventSandboxQuarantined, payload); err != nil {
		if errors.Is(err, core.ErrConflict) {
			return p.convergedFinal(ctx, sandboxID, core.SandboxQuarantined)
		}
		return err
	}
	return ErrDiscard
}

func (p *Provisioner) convergedFinal(ctx context.Context, id string, state core.SandboxState) error {
	current, err := p.store.GetSandbox(ctx, id)
	if err == nil && current.State() == state {
		return nil
	}
	if err != nil {
		return err
	}
	return core.ErrConflict
}

func sameOperation(a, b core.ProviderOperation) bool {
	return a.ExternalID == b.ExternalID && a.InstanceKey == b.InstanceKey && a.Status == b.Status && a.Error == b.Error && string(a.Handle.RawMessage()) == string(b.Handle.RawMessage())
}
func usableProviderOperation(operation core.ProviderOperation) bool {
	return operation.ExternalID != "" && operation.InstanceKey != "" && operation.Handle.Valid()
}
func errOr(err error, fallback string) error {
	if err != nil {
		return err
	}
	return errors.New(fallback)
}

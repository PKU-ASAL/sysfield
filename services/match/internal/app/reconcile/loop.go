// Package reconcile is the convergence loop: it turns campaign.Decide, a
// pure function, into something that actually converges. See event.go's
// package comment for the layering rule this package must keep.
package reconcile

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// Loop is the convergence loop described in docs/concepts/architecture.md 第三节.
// Nothing survives between rounds but what AssignmentStore already
// committed: see AssignmentStore.LoadActive's doc, and property 5,
// 从状态重新推导、不从队列 — a Loop is deliberately cheap to discard and
// rebuild, because it carries no state of its own beyond its ports.
type Loop struct {
	store           AssignmentStore
	observer        TopologyObserver
	clock           Clock
	masterKey       []byte
	accessReleaser  AccessReleaser
	resources       coordination.ResourceCoordinator
	stepTimeout     time.Duration
	workers         int
	runtimeStore    RuntimeOperationStore
	runtimeExecutor *RuntimeOperationExecutor
	applyTTL        time.Duration
	applyStore      ApplyOperationStore
	applyExecutor   *ApplyOperationExecutor
	placer          Placer
	runtimeInputs   RuntimeInputsProvider

	// failureSeen tracks when an assignment's topology first reported a failed
	// phase. A rebuild destroys live resources, so a single transient health
	// scan (a guest agent reconnecting, a momentary drift) must not trigger one;
	// the loop waits failureGrace before acting.
	failureMu    sync.Mutex
	failureSeen  map[string]time.Time
	lastPhase    map[string]campaign.Phase
	failureGrace time.Duration
}

// NewLoop builds a Loop over the given ports. Every dependency is a port
// interface, never a concrete adapter — this package may not know how any
// of them actually talk to storage, the runtime, or an event table. masterKey is
// the HMAC key the executor uses to re-derive each assignment's canary
// plaintext at apply time; the plaintext is never stored, so the loop must
// reproduce it from (masterKey, assignmentID) before it can fill the runtime's
// sensitive inputs.
func NewLoop(store AssignmentStore, observer TopologyObserver, clock Clock, masterKey []byte) *Loop {
	return &Loop{store: store, observer: observer, clock: clock, masterKey: masterKey,
		failureSeen: map[string]time.Time{}, lastPhase: map[string]campaign.Phase{},
		failureGrace: DefaultFailureGrace}
}

// DefaultFailureGrace is how long a failed topology observation must persist
// before the loop rebuilds the generation. Health observations can be
// transiently false while a Windows guest agent reconnects; a rebuild tears the
// environment down, so it waits for the failure to be real.
const DefaultFailureGrace = 90 * time.Second

// WithFailureGrace overrides the transient-failure grace window.
func (l *Loop) WithFailureGrace(d time.Duration) *Loop {
	if d > 0 {
		l.failureGrace = d
	}
	return l
}

func (l *Loop) WithAccessReleaser(releaser AccessReleaser) *Loop {
	l.accessReleaser = releaser
	return l
}

func (l *Loop) CoordinateResources(c coordination.ResourceCoordinator) *Loop {
	l.resources = c
	return l
}
func (l *Loop) WithStepTimeout(d time.Duration) *Loop {
	if d > 0 {
		l.stepTimeout = d
	}
	return l
}
func (l *Loop) WithWorkers(n int) *Loop {
	if n > 0 {
		l.workers = n
	}
	return l
}

// WithRuntimeOperations enables durable destroy/suspend progress recovery.
func (l *Loop) WithRuntimeOperations(store RuntimeOperationStore, runtime DestroyRuntime, cleanup CleanupRuntime) *Loop {
	l.runtimeStore = store
	l.runtimeExecutor = NewRuntimeOperationExecutor(store, runtime, cleanup)
	return l
}

// RunRound executes one convergence pass: load every active assignment,
// decide and execute an action for each, then report which managed
// topologies no expected assignment claims.
//
// One assignment's trouble does not stop the round: per-assignment errors
// are joined and returned alongside whatever RoundReport the round did
// manage to produce, so one broken topology cannot stall reconciliation of
// everyone else. This is decision idempotence in practice — the next round,
// or another instance's round running concurrently, will simply try again
// from the state actually committed so far.
func (l *Loop) RunRound(ctx context.Context) (RoundReport, error) {
	started := time.Now()
	if l.resources == nil || l.runtimeExecutor == nil || l.runtimeStore == nil || l.applyStore == nil || l.applyExecutor == nil {
		return RoundReport{}, errors.New("reconcile: resource coordination and durable operation ports are required")
	}
	records, err := l.store.LoadActive(ctx)
	if err != nil {
		return RoundReport{}, fmt.Errorf("reconcile: load active assignments: %w", err)
	}

	exec := &executor{store: l.store, clock: l.clock, masterKey: l.masterKey}

	var errs []error
	claimed := make([]campaign.Assignment, len(records))
	claimedN := 0
	workers := l.workers
	if workers <= 0 {
		workers = 1
	}
	if workers > len(records) {
		workers = len(records)
	}
	if workers == 0 {
		workers = 1
	}
	results := l.schedule(ctx, exec, records, workers)
	failed, timedOut := 0, 0
	for _, r := range results {
		if r.err != nil {
			failed++
			if errors.Is(r.err, context.DeadlineExceeded) {
				timedOut++
			}
			log.Printf("reconcile assignment=%s error=%v", r.record.Assignment.ID, r.err)
			errs = append(errs, fmt.Errorf("assignment %s: %w", r.record.Assignment.ID, r.err))
		}
		if r.name != "" {
			claim := r.record.Assignment
			claim.TopologyName = r.name
			claimed[claimedN] = claim
			claimedN++
		}
	}
	claimed = claimed[:claimedN]

	managed, err := l.observer.ListManaged(ctx, campaign.TopologyNamePrefix)
	if err != nil {
		errs = append(errs, fmt.Errorf("reconcile: list managed topologies: %w", err))
	}

	report := RoundReport{
		Considered: len(records),
		Failed:     failed, TimedOut: timedOut, Elapsed: time.Since(started),
		Orphans: campaign.OrphanTopologies(managed, claimed),
	}
	return report, errors.Join(errs...)
}


// holdTransientFailure reports whether a failed topology observation should be
// held for the grace window instead of being acted on immediately.
//
// A rebuild destroys a live generation, so a topology that was healthy and then
// reports failed for a single scan (a Windows guest agent reconnecting, a
// momentary drift) must be re-observed before the loop tears it down. A
// topology that has never been observed before is treated as already failed:
// there is no healthy baseline to protect, and callers that resume a failed
// generation still need to rebuild it.
func (l *Loop) holdTransientFailure(id string, observed *campaign.TopologyStatus) bool {
	failed := observed != nil &&
		(observed.Phase == campaign.PhaseFailed || observed.Phase == campaign.PhaseDestroyed)
	grace := l.failureGrace
	if grace <= 0 {
		grace = DefaultFailureGrace
	}

	l.failureMu.Lock()
	defer l.failureMu.Unlock()
	if l.failureSeen == nil {
		l.failureSeen = map[string]time.Time{}
	}
	if l.lastPhase == nil {
		l.lastPhase = map[string]campaign.Phase{}
	}
	prev, known := l.lastPhase[id]
	if observed != nil {
		l.lastPhase[id] = observed.Phase
	}
	if !failed {
		delete(l.failureSeen, id)
		return false
	}
	now := l.clock.Now()
	if !known || (prev != campaign.PhaseFailed && prev != campaign.PhaseDestroyed) {
		if !known {
			delete(l.failureSeen, id)
			return false
		}
		l.failureSeen[id] = now
		log.Printf("reconcile assignment=%s holding failed observation for %s", id, grace)
		return true
	}
	first, seen := l.failureSeen[id]
	if !seen {
		l.failureSeen[id] = now
		return true
	}
	if now.Sub(first) < grace {
		return true
	}
	delete(l.failureSeen, id)
	return false
}

func (l *Loop) reread(ctx context.Context, id string) (AssignmentRecord, bool, error) {
	return l.store.LoadCandidate(ctx, id)
}

// processRecord derives record's current-generation topology name, observes
// it, asks campaign.Decide what to do, executes that action, and returns the
// name that now belongs to this assignment — the current-generation name
// unless the action advanced the generation, in which case the new one.
func (l *Loop) processRecord(ctx context.Context, exec *executor, record AssignmentRecord) (string, error) {
	name, err := record.Assignment.TopologyForGeneration(record.Assignment.Generation)
	if err != nil {
		return "", fmt.Errorf("derive topology name: %w", err)
	}
	if record.CampaignState == campaign.StateArchived || record.Assignment.Retired {
		return name, l.archiveDurable(ctx, exec, record)
	}
	if record.Assignment.AdminPaused && l.accessReleaser != nil {
		if err := l.accessReleaser.RevokeAccess(ctx, record.Assignment.ID); err != nil {
			return name, err
		}
	}
	if handled, claimed, err := l.recoverPriorOperations(ctx, exec, record); handled {
		if claimed != "" {
			name = claimed
		}
		return name, err
	}
	key := RuntimeOperationKey(record.Assignment.ID, record.Assignment.Generation, RuntimeIntentRebuild, record.Assignment.IntentRevision)
	completed, err := l.applyStore.FindByOperationKey(ctx, key)
	if err != nil {
		return name, err
	}
	if completed != nil && completed.Status == RuntimeStatusSucceeded && record.Assignment.Active && !record.SuspendPending {
		advanced, err := l.advanceRebuild(ctx, exec, record)
		if advanced != "" {
			name = advanced
		}
		return name, err
	}
	if record.SuspendPending {
		return name, l.suspendDurable(ctx, record, name)
	}
	observed, err := l.observer.Observe(ctx, name)
	if err != nil {
		return name, fmt.Errorf("observe: %w", err)
	}

	if l.holdTransientFailure(record.Assignment.ID, observed) {
		return name, nil
	}

	action := campaign.Decide(campaign.DecisionInput{
		Assignment:      record.Assignment,
		Observed:        observed,
		CampaignState:   record.CampaignState,
		RebuildBudget:   record.RebuildBudget,
		Now:             l.clock.Now(),
		CleanupComplete: record.CleanupComplete,
		CleanupTracked:  record.CleanupTracked,
	})

	switch action.Kind {
	case campaign.ActionWait:
		return name, nil
	case campaign.ActionSuspend:
		return name, l.suspendDurable(ctx, record, name)
	case campaign.ActionCreate:
		return name, l.createDurable(ctx, exec, record, name)
	case campaign.ActionRebuild:
		advanced, err := l.rebuildDurable(ctx, exec, record, name)
		if advanced != "" {
			name = advanced
		}
		return name, err
	case campaign.ActionCommitReady:
		return name, exec.commitReady(ctx, record, observed)
	case campaign.ActionCommitFailed:
		return name, exec.commitFailed(ctx, record, action, observed)
	default:
		return name, fmt.Errorf("reconcile: unknown action kind %q", action.Kind)
	}
}

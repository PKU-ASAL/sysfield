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

	"github.com/pku-asal/cyberfield/internal/app/coordination"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// Loop is the convergence loop described in docs/architecture.md 第三节.
// Nothing survives between rounds but what AssignmentStore already
// committed: see AssignmentStore.LoadActive's doc, and property 5,
// 从状态重新推导、不从队列 — a Loop is deliberately cheap to discard and
// rebuild, because it carries no state of its own beyond its ports.
type Loop struct {
	gate                         sync.Locker
	store                        AssignmentStore
	observer                     TopologyObserver
	actuator                     TopologyActuator
	events                       EventAppender
	clock                        Clock
	masterKey                    []byte
	accessReleaser               AccessReleaser
	waitForStateDuringConverging bool
	coordinator                  coordination.Coordinator
	workers                      int
	runtimeStore                 RuntimeOperationStore
	runtimeExecutor              *RuntimeOperationExecutor
}

// NewLoop builds a Loop over the given ports. Every dependency is a port
// interface, never a concrete adapter — this package may not know how any
// of them actually talk to storage, sysbox, or an event table. masterKey is
// the HMAC key the executor uses to re-derive each assignment's canary
// plaintext at apply time; the plaintext is never stored, so the loop must
// reproduce it from (masterKey, assignmentID) before it can fill sysbox's
// sensitive inputs.
func NewLoop(store AssignmentStore, observer TopologyObserver, actuator TopologyActuator, events EventAppender, clock Clock, masterKey []byte) *Loop {
	return &Loop{store: store, observer: observer, actuator: actuator, events: events, clock: clock, masterKey: masterKey}
}

func (l *Loop) WithAccessReleaser(releaser AccessReleaser) *Loop {
	l.accessReleaser = releaser
	return l
}

// Coordinate serializes each round's snapshot and external effects with
// activation, archive, reset and provisioning in the single-controller process.
func (l *Loop) Coordinate(gate sync.Locker) *Loop { l.gate = gate; return l }

// CoordinateWith schedules assignments by team. The coordinator is keyed by
// team ID, so unrelated teams never wait behind a slow provider operation.
func (l *Loop) CoordinateWith(c coordination.Coordinator) *Loop { l.coordinator = c; return l }

// WithWorkers bounds the number of assignments processed in one round. The
// default remains one until deployments explicitly opt into concurrency.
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

// WithVMStartupStateWait enables the provider-specific startup grace period
// without changing Docker's rebuild semantics.
func (l *Loop) WithVMStartupStateWait() *Loop {
	l.waitForStateDuringConverging = true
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
	if l.gate != nil && l.coordinator == nil {
		l.gate.Lock()
		defer l.gate.Unlock()
	}
	records, err := l.store.LoadActive(ctx)
	if err != nil {
		return RoundReport{}, fmt.Errorf("reconcile: load active assignments: %w", err)
	}

	exec := &executor{store: l.store, observer: l.observer, actuator: l.actuator, events: l.events, clock: l.clock, masterKey: l.masterKey, accessReleaser: l.accessReleaser}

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
	type result struct {
		record AssignmentRecord
		name   string
		err    error
	}
	jobs := make(chan AssignmentRecord)
	results := make(chan result, len(records))
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for record := range jobs {
				// Re-read under the team scope so a snapshot from the round cannot
				// drive an external operation after activation/reset committed.
				fresh, ok, rereadErr := l.reread(ctx, record.Assignment.ID)
				if rereadErr != nil {
					results <- result{record: record, err: fmt.Errorf("reread assignment: %w", rereadErr)}
					continue
				}
				if !ok {
					results <- result{record: record, err: fmt.Errorf("assignment disappeared before execution")}
					continue
				}
				record = fresh
				run := func(runCtx context.Context) error {
					name, err := l.processRecord(runCtx, exec, record)
					results <- result{record, name, err}
					return err
				}
				if l.coordinator != nil {
					_ = l.coordinator.Run(ctx, TeamScopeKey(record.Assignment.CampaignID, record.Assignment.TeamID), run)
				} else {
					_ = run(ctx)
				}
			}
		}()
	}
	for _, record := range records {
		jobs <- record
	}
	close(jobs)
	wg.Wait()
	close(results)
	for r := range results {
		if r.err != nil {
			log.Printf("reconcile assignment=%s topology=%s error=%v", r.record.Assignment.ID, r.record.Assignment.TopologyName, r.err)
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
		Orphans:    campaign.OrphanTopologies(managed, claimed),
	}
	return report, errors.Join(errs...)
}

func TeamScopeKey(campaignID, teamID string) string {
	return fmt.Sprintf("%d:%s:%d:%s", len(campaignID), campaignID, len(teamID), teamID)
}

func (l *Loop) reread(ctx context.Context, id string) (AssignmentRecord, bool, error) {
	records, err := l.store.LoadActive(ctx)
	if err != nil {
		return AssignmentRecord{}, false, err
	}
	for _, r := range records {
		if r.Assignment.ID == id {
			return r, true, nil
		}
	}
	return AssignmentRecord{}, false, nil
}

// processRecord derives record's current-generation topology name, observes
// it, asks campaign.Decide what to do, executes that action, and returns the
// name that now belongs to this assignment — the current-generation name
// unless the action advanced the generation, in which case the new one.
func (l *Loop) processRecord(ctx context.Context, exec *executor, record AssignmentRecord) (string, error) {
	name, err := campaign.DeriveTopologyName(
		record.Assignment.CampaignID, record.Assignment.TeamID, record.Assignment.ScenarioRevisionID, record.Assignment.Generation)
	if err != nil {
		return "", fmt.Errorf("derive topology name: %w", err)
	}
	observed, err := l.observer.Observe(ctx, name)
	if err != nil {
		return name, fmt.Errorf("observe: %w", err)
	}

	// A reactivated assignment must finish its previous asynchronous teardown
	// before observing ready or applying the same generation. This intent is
	// persisted, so a cancelled round or restarted process cannot forget it.
	if record.SuspendPending && record.CampaignState != campaign.StateArchived {
		if l.runtimeExecutor != nil && l.runtimeStore != nil {
			op, err := l.runtimeStore.Ensure(ctx, record.Assignment.ID, record.Assignment.Generation, RuntimeIntentSuspend, name)
			if err != nil {
				return name, err
			}
			if err = l.runtimeExecutor.Step(ctx, op.ID); err != nil {
				return name, err
			}
			latest, err := l.runtimeStore.Load(ctx, op.ID)
			if err != nil {
				return name, err
			}
			if latest.Status == RuntimeStatusSucceeded {
				_, err = l.store.CompleteSuspend(ctx, record.Assignment.ID, record.Version)
				return name, err
			}
			return name, nil
		}
		if observed == nil {
			_, err := l.store.CompleteSuspend(ctx, record.Assignment.ID, record.Version)
			return name, err
		}
		return name, exec.suspend(ctx, record)
	}

	action := campaign.Decide(campaign.DecisionInput{
		Assignment:                   record.Assignment,
		Observed:                     observed,
		CampaignState:                record.CampaignState,
		RebuildBudget:                record.RebuildBudget,
		Now:                          l.clock.Now(),
		CleanupComplete:              record.CleanupComplete,
		CleanupTracked:               record.CleanupTracked,
		WaitForStateDuringConverging: l.waitForStateDuringConverging,
	})

	advancedName, err := exec.run(ctx, record, action, name, observed)
	if advancedName != "" {
		name = advancedName
	}
	return name, err
}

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
	if l.gate != nil {
		l.gate.Lock()
		defer l.gate.Unlock()
	}
	records, err := l.store.LoadActive(ctx)
	if err != nil {
		return RoundReport{}, fmt.Errorf("reconcile: load active assignments: %w", err)
	}

	exec := &executor{store: l.store, observer: l.observer, actuator: l.actuator, events: l.events, clock: l.clock, masterKey: l.masterKey, accessReleaser: l.accessReleaser}

	var errs []error
	claimed := make([]campaign.Assignment, 0, len(records))
	for _, record := range records {
		name, err := l.processRecord(ctx, exec, record)
		if err != nil {
			log.Printf("reconcile assignment=%s topology=%s error=%v", record.Assignment.ID, record.Assignment.TopologyName, err)
			errs = append(errs, fmt.Errorf("assignment %s: %w", record.Assignment.ID, err))
		}
		if name != "" {
			claim := record.Assignment
			claim.TopologyName = name
			claimed = append(claimed, claim)
		}
	}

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

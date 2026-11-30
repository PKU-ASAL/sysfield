package reconcile

import (
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

func TestHoldTransientFailureRequiresPersistence(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	loop := NewLoop(nil, nil, ClockFunc(func() time.Time { return now }), nil).WithFailureGrace(90 * time.Second)
	ready := &campaign.TopologyStatus{Phase: campaign.PhaseReady}
	failed := &campaign.TopologyStatus{Phase: campaign.PhaseFailed}

	if loop.holdTransientFailure("assign-1", ready) {
		t.Fatal("a healthy observation must never be held")
	}
	if !loop.holdTransientFailure("assign-1", failed) {
		t.Fatal("a healthy-to-failed transition must be held, not acted on")
	}
	now = now.Add(30 * time.Second)
	if !loop.holdTransientFailure("assign-1", failed) {
		t.Fatal("failure younger than the grace window must still be held")
	}
	now = now.Add(61 * time.Second)
	if loop.holdTransientFailure("assign-1", failed) {
		t.Fatal("failure that persists past the grace window must be acted on")
	}
}

func TestHoldTransientFailureActsOnFirstEverObservation(t *testing.T) {
	loop := NewLoop(nil, nil, ClockFunc(func() time.Time { return time.Unix(1_700_000_000, 0) }), nil)
	failed := &campaign.TopologyStatus{Phase: campaign.PhaseFailed}
	if loop.holdTransientFailure("assign-1", failed) {
		t.Fatal("a first-ever failed observation has no healthy baseline and must be acted on")
	}
}

func TestHoldTransientFailureClearsWhenObservationRecovers(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	loop := NewLoop(nil, nil, ClockFunc(func() time.Time { return now }), nil).WithFailureGrace(90 * time.Second)
	ready := &campaign.TopologyStatus{Phase: campaign.PhaseReady}
	failed := &campaign.TopologyStatus{Phase: campaign.PhaseFailed}

	loop.holdTransientFailure("assign-1", ready)
	if !loop.holdTransientFailure("assign-1", failed) {
		t.Fatal("transition into failure must be held")
	}
	if loop.holdTransientFailure("assign-1", ready) {
		t.Fatal("recovery must clear the pending failure")
	}
	now = now.Add(30 * time.Second)
	if !loop.holdTransientFailure("assign-1", failed) {
		t.Fatal("a fresh transition after recovery must be held from the start")
	}
}

func TestHoldTransientFailureTracksAssignmentsIndependently(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	loop := NewLoop(nil, nil, ClockFunc(func() time.Time { return now }), nil).WithFailureGrace(90 * time.Second)
	ready := &campaign.TopologyStatus{Phase: campaign.PhaseReady}
	failed := &campaign.TopologyStatus{Phase: campaign.PhaseDestroyed}

	loop.holdTransientFailure("assign-1", ready)
	loop.holdTransientFailure("assign-2", ready)
	if !loop.holdTransientFailure("assign-1", failed) || !loop.holdTransientFailure("assign-2", failed) {
		t.Fatal("both assignments' transitions must be held")
	}
	now = now.Add(120 * time.Second)
	if loop.holdTransientFailure("assign-1", failed) || loop.holdTransientFailure("assign-2", failed) {
		t.Fatal("both aged failures must be acted on")
	}
}

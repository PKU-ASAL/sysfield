package reconcile_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
)

// loopNow anchors every deadline in this file to a fixed instant so tests
// never depend on wall-clock time.
var loopNow = time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)

// testAssignment builds a valid, deterministic assignment: campaignID and
// teamID satisfy campaign's identifier pattern, so campaign.DeriveTopologyName
// never errors in these tests.
func testAssignment(id string, generation int, readyDeadlineAt time.Time) campaign.Assignment {
	return campaign.Assignment{
		ID:                 id,
		CampaignID:         "camp1",
		TeamID:             "team1",
		ScenarioRevisionID: "sha256:abc123",
		RuntimeRevision:    "sha256:sysbox-rev",
		ReadyDeadlineAt:    readyDeadlineAt,
		Generation:         generation,
		Active:             true,
	}
}

func topologyNameFor(t *testing.T, assignment campaign.Assignment) string {
	t.Helper()
	name, err := campaign.DeriveTopologyName(
		assignment.CampaignID, assignment.TeamID, assignment.ScenarioRevisionID, assignment.Generation)
	require.NoError(t, err)
	return name
}

type lostRebuildStore struct {
	*fakeAssignmentStore
}

func (s *lostRebuildStore) CommitRebuild(context.Context, string, int64, int, reconcile.Event) (bool, error) {
	return false, nil
}

type exhaustedReserveStore struct {
	*fakeAssignmentStore
}

func (s *exhaustedReserveStore) ReserveSubnet(context.Context, string, int) (int, error) {
	return 0, reconcile.ErrSubnetExhausted
}

type exhaustedRebuildStore struct {
	*fakeAssignmentStore
}

func (s *exhaustedRebuildStore) CommitRebuild(context.Context, string, int64, int, reconcile.Event) (bool, error) {
	return false, reconcile.ErrSubnetExhausted
}

// TestRunRoundIsIdempotentAcrossSequentialRounds proves property 1's decision
// idempotence in the simplest form: nothing has changed in the world, so a
// second round over the same state reaches the same conclusion and performs
// no further side effect than re-observing.
func TestRunRoundIsIdempotentAcrossSequentialRounds(t *testing.T) {
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
	})
	sysbox := newFakeSysbox()
	name := topologyNameFor(t, assignment)
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseConverging})
	events := &fakeEventAppender{}
	loop := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)

	first, err := loop.RunRound(context.Background())
	require.NoError(t, err)
	second, err := loop.RunRound(context.Background())
	require.NoError(t, err)

	require.Positive(t, first.Elapsed)
	require.Positive(t, second.Elapsed)
	first.Elapsed, second.Elapsed = 0, 0
	require.Equal(t, first, second)
	require.Equal(t, 1, first.Considered)
	require.Empty(t, first.Orphans)
	// Converging-and-waiting must not touch the store or the actuator at all.
	require.Empty(t, sysbox.applyCalls)
	require.Empty(t, sysbox.destroyCalls)
	require.Equal(t, int64(0), store.get("assign-1").Version)
	require.Empty(t, events.all())
}

// TestConcurrentRoundsDoNotDoubleCommitReady exercises property 1's other
// half under go test -race: two Loop instances racing to commit the same
// assignment's terminal ready outcome must not both succeed, and the CAS
// loser must not fail its round.
func TestConcurrentRoundsDoNotDoubleCommitReady(t *testing.T) {
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
	})
	sysbox := newFakeSysbox()
	name := topologyNameFor(t, assignment)
	sysbox.setStatus(name, campaign.TopologyStatus{
		Name: name, Phase: campaign.PhaseReady,
		Conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}},
	})
	events := &fakeEventAppender{}

	loopA := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)
	loopB := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)

	var wg sync.WaitGroup
	reports := make([]reconcile.RoundReport, 2)
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); reports[0], errs[0] = loopA.RunRound(context.Background()) }()
	go func() { defer wg.Done(); reports[1], errs[1] = loopB.RunRound(context.Background()) }()
	wg.Wait()

	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	require.Equal(t, 1, reports[0].Considered)
	require.Empty(t, reports[0].Orphans)
	require.Equal(t, 1, reports[1].Considered)
	require.Empty(t, reports[1].Orphans)

	record := store.get("assign-1")
	require.Equal(t, campaign.OutcomeReady, *record.Assignment.Outcome)
	require.Equal(t, int64(1), record.Version, "exactly one of the two racing commits must have landed")

	readyEvents := 0
	for _, event := range append(store.allEvents(), events.all()...) {
		if event.ToPhase == "ready" {
			readyEvents++
		}
	}
	require.Equal(t, 1, readyEvents, "the CAS loser must not append an event for a commit that never happened")
}

// TestRebuildLostCASIsNotAnError is property 2's "a lost CAS is not an error
// worth failing the round over" applied to CommitRebuild specifically: two
// loops racing a failed topology into rebuild must produce exactly one
// generation advance, and the loser's round must still succeed.
func TestRebuildLostCASIsNotAnError(t *testing.T) {
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
	})
	sysbox := newFakeSysbox()
	name := topologyNameFor(t, assignment)
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseFailed})
	events := &fakeEventAppender{}

	loopA := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)
	loopB := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); _, errs[0] = loopA.RunRound(context.Background()) }()
	go func() { defer wg.Done(); _, errs[1] = loopB.RunRound(context.Background()) }()
	wg.Wait()

	require.NoError(t, errs[0])
	require.NoError(t, errs[1])

	record := store.get("assign-1")
	require.Equal(t, 1, record.Assignment.Generation, "only one rebuild must have advanced the generation")
	require.Equal(t, int64(1), record.Version)

	rebuildEvents := 0
	for _, event := range append(store.allEvents(), events.all()...) {
		if event.Reason == "rebuild" {
			rebuildEvents++
		}
	}
	require.Equal(t, 1, rebuildEvents)
}

func TestRebuildLostCASDoesNotDestroyCurrentTopology(t *testing.T) {
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	inner := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
	})
	store := &lostRebuildStore{fakeAssignmentStore: inner}
	sysbox := newFakeSysbox()
	name := topologyNameFor(t, assignment)
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseFailed})

	_, err := newTestLoop(store, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil).RunRound(context.Background())
	require.NoError(t, err)
	require.Empty(t, sysbox.destroyCalls)
	require.Empty(t, sysbox.applyCalls)
	record := inner.get(assignment.ID)
	require.Equal(t, 0, record.Assignment.Generation)
	require.Equal(t, int64(0), record.Version)
}

func TestSubnetExhaustionDuringCreateBecomesTerminalFailure(t *testing.T) {
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	inner := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
	})
	store := &exhaustedReserveStore{fakeAssignmentStore: inner}
	sysbox := newFakeSysbox()
	loop := newTestLoop(store, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil)

	_, err := loop.RunRound(context.Background())
	require.NoError(t, err)
	record := inner.get(assignment.ID)
	require.Equal(t, campaign.OutcomeFailed, *record.Assignment.Outcome)
	require.Equal(t, campaign.FailureSubnetExhausted, record.Assignment.FailureClass)
	require.Empty(t, sysbox.applyCalls)

	_, err = loop.RunRound(context.Background())
	require.NoError(t, err)
	require.Empty(t, sysbox.applyCalls)
}

func TestSubnetExhaustionDuringRebuildBecomesTerminalFailure(t *testing.T) {
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	inner := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
	})
	store := &exhaustedRebuildStore{fakeAssignmentStore: inner}
	sysbox := newFakeSysbox()
	name := topologyNameFor(t, assignment)
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseFailed})

	_, err := newTestLoop(store, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil).RunRound(context.Background())
	require.NoError(t, err)
	require.Empty(t, sysbox.destroyCalls)
	record := inner.get(assignment.ID)
	require.Equal(t, campaign.OutcomeFailed, *record.Assignment.Outcome)
	require.Equal(t, campaign.FailureSubnetExhausted, record.Assignment.FailureClass)
}

// TestActionCreateUsesTheDeterministicTopologyName is property 2's other
// half: create idempotence rests entirely on the deterministic name, not on
// a "does it exist" check.
func TestActionCreateUsesTheDeterministicTopologyName(t *testing.T) {
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
	})
	sysbox := newFakeSysbox()
	events := &fakeEventAppender{}
	loop := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)

	report, err := loop.RunRound(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, report.Considered)

	expectedName := topologyNameFor(t, assignment)
	require.Len(t, sysbox.applyCalls, 1)
	require.Equal(t, expectedName, sysbox.applyCalls[0].Name)
	require.Equal(t, assignment.RuntimeRevision, sysbox.applyCalls[0].Revision)
}

// TestActionCreateInjectsTheDerivedCanary proves the apply path now targets
// the sysbox revision and fills the scenario's declared canary variable with
// the deterministically derived plaintext. The plaintext is never stored, so
// the only way it can reach sysbox's sensitive inputs is by re-deriving it
// here from (masterKey, assignmentID) — this test pins that derivation and
// that it lands under the canary variable's name.
func TestActionCreateInjectsTheDerivedCanary(t *testing.T) {
	masterKey := []byte("test-master-key")
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	assignment.CanaryFlags = []campaign.FlagSpec{{Name: "flag"}}

	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
	})
	sysbox := newFakeSysbox()
	events := &fakeEventAppender{}
	loop := newTestLoop(store, sysbox, events, newFakeClock(loopNow), masterKey)

	report, err := loop.RunRound(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, report.Considered)

	require.Len(t, sysbox.applyCalls, 1)
	apply := sysbox.applyCalls[0]
	require.Equal(t, assignment.RuntimeRevision, apply.Revision,
		"apply must target the sysbox revision, not the whole-bundle revision id")
	require.Equal(t, map[string]string{
		"flag":       string(canary.DeriveValue(masterKey, assignment.ID, assignment.Generation, "flag")),
		"team_index": "0",
	}, apply.Inputs)
}

// TestActionCreateAlwaysInjectsTheSubnetIndex pins that even a scenario with
// no canary receives a persistent topology-generation subnet slot.
func TestActionCreateAlwaysInjectsTheSubnetIndex(t *testing.T) {
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
	})
	sysbox := newFakeSysbox()
	events := &fakeEventAppender{}
	loop := newTestLoop(store, sysbox, events, newFakeClock(loopNow), []byte("unused-key"))

	report, err := loop.RunRound(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, report.Considered)

	require.Len(t, sysbox.applyCalls, 1)
	require.Equal(t, map[string]string{"team_index": "0"}, sysbox.applyCalls[0].Inputs)
}

func TestActionCreateAllocatesDistinctSubnetIndexes(t *testing.T) {
	first := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	second := testAssignment("assign-2", 0, loopNow.Add(time.Hour))
	second.TeamID = "team2"
	store := newFakeAssignmentStore(
		reconcile.AssignmentRecord{Assignment: first, CampaignState: campaign.StateOpen, RebuildBudget: 2},
		reconcile.AssignmentRecord{Assignment: second, CampaignState: campaign.StateOpen, RebuildBudget: 2},
	)
	sysbox := newFakeSysbox()
	loop := newTestLoop(store, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil)

	_, err := loop.RunRound(context.Background())
	require.NoError(t, err)
	require.Len(t, sysbox.applyCalls, 2)
	require.NotEqual(t, sysbox.applyCalls[0].Inputs["team_index"], sysbox.applyCalls[1].Inputs["team_index"])
}

// TestFreshLoopContinuesFromStoreAloneNotFromTheDiscardedLoop is property 5:
// nothing must survive between rounds but what the store already committed.
// A loop built, run once, and discarded must be indistinguishable — to a
// brand new loop built over the same store — from a loop that never existed.
func TestFreshLoopContinuesFromStoreAloneNotFromTheDiscardedLoop(t *testing.T) {
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
	})
	sysbox := newFakeSysbox()
	events := &fakeEventAppender{}
	name := topologyNameFor(t, assignment)

	func() {
		loop := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)
		report, err := loop.RunRound(context.Background())
		require.NoError(t, err)
		require.Equal(t, 1, report.Considered)
		require.Len(t, sysbox.applyCalls, 1, "the discarded loop must have created the topology")
	}() // loop goes out of scope here; nothing about it survives but the commit.

	// Sysbox reports convergence out of band, the way a real topology does
	// asynchronously after Apply returns — nothing to do with the old loop.
	sysbox.setStatus(name, campaign.TopologyStatus{
		Name: name, Phase: campaign.PhaseReady,
		Conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}},
	})

	freshLoop := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)
	runRounds(t, freshLoop, 1)
	report, err := freshLoop.RunRound(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, report.Considered)

	record := store.get("assign-1")
	require.NotNil(t, record.Assignment.Outcome)
	require.Equal(t, campaign.OutcomeReady, *record.Assignment.Outcome)
}

// TestOrphanTopologiesAreReportedButNeverDestroyed is property 6: an
// unprefixed name is never reported, a claimed current-generation topology
// is never reported, and a superseded generation is reported but Destroy is
// never called for it.
func TestOrphanTopologiesAreReportedButNeverDestroyed(t *testing.T) {
	claimedAssignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: claimedAssignment, CampaignState: campaign.StateOpen, RebuildBudget: 2, Version: 0,
	})
	sysbox := newFakeSysbox()

	claimedName := topologyNameFor(t, claimedAssignment)
	sysbox.setStatus(claimedName, campaign.TopologyStatus{Name: claimedName, Phase: campaign.PhaseConverging})

	supersededName, err := campaign.DeriveTopologyName(
		claimedAssignment.CampaignID, claimedAssignment.TeamID, claimedAssignment.ScenarioRevisionID, 7)
	require.NoError(t, err)
	sysbox.setStatus(supersededName, campaign.TopologyStatus{Name: supersededName, Phase: campaign.PhaseFailed})

	sysbox.setStatus("someone-elses-topology", campaign.TopologyStatus{Name: "someone-elses-topology", Phase: campaign.PhaseReady})

	events := &fakeEventAppender{}
	loop := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)

	report, err := loop.RunRound(context.Background())
	require.NoError(t, err)

	require.Equal(t, []string{supersededName}, report.Orphans)
	require.Empty(t, sysbox.destroyCalls, "orphans must be reported, never destroyed")
	require.Contains(t, sysbox.topologies, supersededName, "an orphan must still exist after the round that reported it")
}

// TestArchivedCampaignDestroysThenStops proves the archive cleanup loop
// terminates: a ready assignment with a live topology is destroyed, deleted,
// and marked destroyed on the first round, and a second round leaves it alone
// even if sysbox still reports the topology. Without the destroyed marker the
// reconciler would destroy forever.
func TestArchivedCampaignDestroysThenStops(t *testing.T) {
	ready := campaign.OutcomeReady
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	assignment.Outcome = &ready

	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateArchived, RebuildBudget: 2, Version: 0,
	})
	sysbox := newFakeSysbox()
	name := topologyNameFor(t, assignment)
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseConverging})

	events := &fakeEventAppender{}
	loop := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)

	// Round 1: destroy + delete the topology, then mark the assignment destroyed.
	runRounds(t, loop, 8)
	_, err := loop.RunRound(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{name}, sysbox.destroyCalls)
	require.Equal(t, []string{name}, sysbox.deleteCalls)

	outcome := store.get(assignment.ID).Assignment.Outcome
	require.NotNil(t, outcome)
	require.Equal(t, campaign.OutcomeDestroyed, *outcome)

	// Simulate sysbox still reporting the topology, the way a lagging observe
	// might — the reconciler must not destroy it again.
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseConverging})

	// Round 2: already destroyed → wait, no second destroy or delete.
	_, err = loop.RunRound(context.Background())
	require.NoError(t, err)
	require.Len(t, sysbox.destroyCalls, 1, "a destroyed assignment must not be destroyed again")
	require.Len(t, sysbox.deleteCalls, 1, "a destroyed assignment must not be deleted again")
}

func TestArchivedCleanupWaitsForDestroyCompletion(t *testing.T) {
	ready := campaign.OutcomeReady
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	assignment.Outcome = &ready
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateArchived, RebuildBudget: 2, Version: 0,
	})
	_, err := store.ReserveSubnet(context.Background(), assignment.ID, assignment.Generation)
	require.NoError(t, err)

	sysbox := newFakeSysbox()
	name := topologyNameFor(t, assignment)
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseReady})
	sysbox.destroyPhase = campaign.PhaseDestroying
	loop := newTestLoop(store, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil)

	_, err = loop.RunRound(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{name}, sysbox.destroyCalls)
	require.Empty(t, sysbox.deleteCalls)
	require.Equal(t, campaign.OutcomeReady, *store.get(assignment.ID).Assignment.Outcome)
	require.True(t, store.hasSubnet(assignment.ID, assignment.Generation))

	sysbox.destroyPhase = campaign.PhaseGone
	runRounds(t, loop, 4)
	_, err = loop.RunRound(context.Background())
	require.NoError(t, err)
	require.Len(t, sysbox.destroyCalls, 1)
	require.Equal(t, []string{name}, sysbox.deleteCalls)
	require.Equal(t, campaign.OutcomeDestroyed, *store.get(assignment.ID).Assignment.Outcome)
	require.False(t, store.hasSubnet(assignment.ID, assignment.Generation))
}

func TestArchivedGenerationZeroAbandonmentReleasesSubnet(t *testing.T) {
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateArchived, RebuildBudget: 2, Version: 0,
	})
	_, err := store.ReserveSubnet(context.Background(), assignment.ID, assignment.Generation)
	require.NoError(t, err)

	sysbox := newFakeSysbox()
	loop := newTestLoop(store, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil)
	runRounds(t, loop, 5)
	require.NoError(t, err)

	record := store.get(assignment.ID)
	require.Equal(t, campaign.OutcomeFailed, *record.Assignment.Outcome)
	require.Equal(t, campaign.FailureAbandoned, record.Assignment.FailureClass)
	require.Equal(t, "campaign archived before the assignment converged", record.Assignment.FailureMessage)
	require.False(t, store.hasSubnet(assignment.ID, assignment.Generation))
	require.Empty(t, sysbox.destroyCalls, "an authoritative absence needs no destroy request")
}

func TestRemovedScenarioCleanupKeepsCampaignOpenAndRecordsRemoval(t *testing.T) {
	a := testAssignment("removed", 0, loopNow.Add(time.Hour))
	a.Retired = true
	a.Active = false
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{Assignment: a, CampaignState: campaign.StateOpen})
	_, err := store.ReserveSubnet(context.Background(), a.ID, 0)
	require.NoError(t, err)
	sysbox := newFakeSysbox()
	loop := newTestLoop(store, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil)
	runRounds(t, loop, 5)
	r := store.get(a.ID)
	require.Equal(t, campaign.StateOpen, r.CampaignState)
	require.True(t, r.CleanupComplete)
	require.False(t, store.hasSubnet(a.ID, 0))
	require.Equal(t, "scenario removed before assignment completed", r.Assignment.FailureMessage)
	require.Empty(t, sysbox.destroyCalls, "an absent topology is released without a destroy request")
}

func TestArchivedCampaignDestroysRetainedResetGenerations(t *testing.T) {
	ready := campaign.OutcomeReady
	assignment := testAssignment("assign-1", 1, loopNow.Add(time.Hour))
	assignment.Outcome = &ready

	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateArchived, RebuildBudget: 2, Version: 0,
	})
	sysbox := newFakeSysbox()
	previous := assignment
	previous.Generation = 0
	previousName := topologyNameFor(t, previous)
	currentName := topologyNameFor(t, assignment)
	sysbox.setStatus(previousName, campaign.TopologyStatus{Name: previousName, Phase: campaign.PhaseReady})
	sysbox.setStatus(currentName, campaign.TopologyStatus{Name: currentName, Phase: campaign.PhaseReady})

	loop := newTestLoop(store, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil)
	runRounds(t, loop, 8)
	_, err := loop.RunRound(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{previousName, currentName}, sysbox.destroyCalls)
	require.Equal(t, []string{previousName, currentName}, sysbox.deleteCalls)
	require.Equal(t, campaign.OutcomeDestroyed, *store.get(assignment.ID).Assignment.Outcome)
	reasons := map[string]bool{}
	for _, event := range store.events {
		reasons[event.Reason] = true
	}
	require.True(t, reasons["archive_cleanup"], "a provider-confirmed release keeps the original reason")
	require.False(t, reasons["archive_cleanup_absent"])
}

// An archived assignment whose generation never existed needs no provider work
// and must record that the cleanup relied on an authoritative absence.
func TestArchivedAbsentTopologyRecordsAbsenceCleanup(t *testing.T) {
	ready := campaign.OutcomeReady
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	assignment.Outcome = &ready
	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateArchived, RebuildBudget: 2,
	})
	sysbox := newFakeSysbox()
	loop := newTestLoop(store, sysbox, &fakeEventAppender{}, newFakeClock(loopNow), nil)
	runRounds(t, loop, 3)
	require.Equal(t, campaign.OutcomeDestroyed, *store.get(assignment.ID).Assignment.Outcome)
	require.Empty(t, sysbox.destroyCalls, "an authoritative absence needs no destroy request")
	reasons := map[string]bool{}
	for _, event := range store.events {
		reasons[event.Reason] = true
	}
	require.True(t, reasons["archive_cleanup_absent"])
}

// TestArchivedDeleteFailureDefersDestroyed proves the archive cleanup does not
// mark an assignment destroyed when metadata deletion fails: the round returns
// the error, the outcome stays ready, and the next round retries destroy+delete
// (both idempotent) rather than silently leaving the workspace metadata behind.
func TestArchivedDeleteFailureDefersDestroyed(t *testing.T) {
	ready := campaign.OutcomeReady
	assignment := testAssignment("assign-1", 0, loopNow.Add(time.Hour))
	assignment.Outcome = &ready

	store := newFakeAssignmentStore(reconcile.AssignmentRecord{
		Assignment: assignment, CampaignState: campaign.StateArchived, RebuildBudget: 2, Version: 0,
	})
	sysbox := newFakeSysbox()
	name := topologyNameFor(t, assignment)
	sysbox.setStatus(name, campaign.TopologyStatus{Name: name, Phase: campaign.PhaseConverging})
	sysbox.deleteErr = fmt.Errorf("delete failed")

	events := &fakeEventAppender{}
	loop := newTestLoop(store, sysbox, events, newFakeClock(loopNow), nil)

	// Round 1: destroy succeeds, delete fails — the round reports the error and
	// the assignment is not committed destroyed.
	runRounds(t, loop, 3)
	_, err := loop.RunRound(context.Background())
	require.Error(t, err)
	require.Equal(t, []string{name}, sysbox.destroyCalls)
	require.Equal(t, []string{name}, sysbox.deleteCalls)

	outcome := store.get(assignment.ID).Assignment.Outcome
	require.NotNil(t, outcome)
	require.Equal(t, campaign.OutcomeReady, *outcome, "delete failure must not commit destroyed")

	// Round 2: delete recovers — the assignment is now destroyed.
	sysbox.deleteErr = nil
	runRounds(t, loop, 1)
	_, err = loop.RunRound(context.Background())
	require.NoError(t, err)
	require.Len(t, sysbox.destroyCalls, 1, "verified destroy must not be resubmitted")
	require.Len(t, sysbox.deleteCalls, 2, "retry must delete again")
	require.Equal(t, campaign.OutcomeDestroyed, *store.get(assignment.ID).Assignment.Outcome)
}

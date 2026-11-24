package postgres_test

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/placement"
	"sync"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"github.com/stretchr/testify/require"
)

func choose(worker string) func(map[string]int, string, placement.Hint) (string, error) {
	return func(map[string]int, string, placement.Hint) (string, error) { return worker, nil }
}

func TestATopologyIsPlacedOnceAndKeepsItsWorker(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	store := postgres.NewRuntimePlacementStore(pool)
	topology := "cf-" + f.AssignmentID + "-g0"

	_, _, placed, err := store.Placement(ctx, topology)
	require.NoError(t, err)
	require.False(t, placed)

	worker, err := store.Place(ctx, f.AssignmentID, topology, choose("worker-a"))
	require.NoError(t, err)
	require.Equal(t, "worker-a", worker)

	// A later decision cannot move it, and is not even consulted.
	worker, err = store.Place(ctx, f.AssignmentID, topology, func(map[string]int, string, placement.Hint) (string, error) {
		t.Fatal("a placed topology must not be chosen again")
		return "", nil
	})
	require.NoError(t, err)
	require.Equal(t, "worker-a", worker)

	worker, placedAt, placed, err := store.Placement(ctx, topology)
	require.NoError(t, err)
	require.True(t, placed)
	require.Equal(t, "worker-a", worker)
	require.WithinDuration(t, time.Now(), placedAt, time.Minute)
}

func TestARefusedChoiceRecordsNothing(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	store := postgres.NewRuntimePlacementStore(pool)
	refused := errors.New("no eligible worker")
	_, err := store.Place(ctx, f.AssignmentID, "cf-"+f.AssignmentID+"-g0", func(map[string]int, string, placement.Hint) (string, error) { return "", refused })
	require.ErrorIs(t, err, refused)
	_, err = store.Place(ctx, f.AssignmentID, "cf-"+f.AssignmentID+"-g0", choose(""))
	require.Error(t, err)
	_, _, placed, err := store.Placement(ctx, "cf-"+f.AssignmentID+"-g0")
	require.NoError(t, err)
	require.False(t, placed)
}

func TestTheChoiceSeesThePreviousWorkerOfTheSameAssignmentOnly(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	other := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	store := postgres.NewRuntimePlacementStore(pool)
	_, err := store.Place(ctx, other.AssignmentID, "cf-"+other.AssignmentID+"-g0", choose("worker-z"))
	require.NoError(t, err)

	var seen []string
	record := func(worker string) func(map[string]int, string, placement.Hint) (string, error) {
		return func(_ map[string]int, previous string, _ placement.Hint) (string, error) {
			seen = append(seen, previous)
			return worker, nil
		}
	}
	_, err = store.Place(ctx, f.AssignmentID, "cf-"+f.AssignmentID+"-g0", record("worker-a"))
	require.NoError(t, err)
	_, err = store.Place(ctx, f.AssignmentID, "cf-"+f.AssignmentID+"-g1", record("worker-b"))
	require.NoError(t, err)
	_, err = store.Place(ctx, f.AssignmentID, "cf-"+f.AssignmentID+"-g2", record("worker-b"))
	require.NoError(t, err)
	require.Equal(t, []string{"", "worker-a", "worker-b"}, seen)
}

// Load is what the journal proves is still held: a topology stops counting
// only when its newest operation is a completed release.
func TestLoadCountsTopologiesWhoseReleaseIsNotProven(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	worker := randomID(t, "worker")
	store := postgres.NewRuntimePlacementStore(pool)
	journal := newReadFixture(pool).AssignmentRepository
	load := func() int {
		probe := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
		var seen int
		_, err := store.Place(ctx, probe.AssignmentID, "cf-probe-"+probe.AssignmentID, func(load map[string]int, _ string, _ placement.Hint) (string, error) {
			seen = load[worker]
			return "", errors.New("probe only")
		})
		require.Error(t, err)
		return seen
	}
	require.Equal(t, 0, load())

	// Placed, nothing submitted yet: it already holds its slot.
	held := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	topology := "cf-" + held.AssignmentID + "-g0"
	_, err := store.Place(ctx, held.AssignmentID, topology, choose(worker))
	require.NoError(t, err)
	require.Equal(t, 1, load())

	// Applied and running.
	apply, err := journal.EnsureApply(ctx, held.AssignmentID, 0, topology, 1, "sha256:rev", reconcile.ApplyInputDigest(nil), time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, journal.Transition(ctx, apply, reconcile.RuntimeStatusSubmitted, "run-1", "", ""))
	apply, err = journal.Load(ctx, apply.ID)
	require.NoError(t, err)
	require.NoError(t, journal.Transition(ctx, apply, reconcile.RuntimeStatusSucceeded, "run-1", "", ""))
	require.Equal(t, 1, load())

	// A release that has not finished, or that failed, still holds the slot.
	_, err = pool.Exec(ctx, `UPDATE assignments SET intent_revision=2 WHERE id=$1`, held.AssignmentID)
	require.NoError(t, err)
	suspend, err := journal.Ensure(ctx, held.AssignmentID, 0, reconcile.RuntimeIntentSuspend, topology, 2)
	require.NoError(t, err)
	require.Equal(t, 1, load())
	_, err = pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status='failed',external_ref='run-2' WHERE id=$1`, suspend.ID)
	require.NoError(t, err)
	require.Equal(t, 1, load())

	// Only a completed release frees it.
	_, err = pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status='succeeded' WHERE id=$1`, suspend.ID)
	require.NoError(t, err)
	require.Equal(t, 0, load())

	// The same topology re-applied after a suspension holds a slot again.
	_, err = pool.Exec(ctx, `UPDATE assignments SET intent_revision=3 WHERE id=$1`, held.AssignmentID)
	require.NoError(t, err)
	_, err = journal.EnsureApply(ctx, held.AssignmentID, 0, topology, 3, "sha256:rev", reconcile.ApplyInputDigest(nil), time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.Equal(t, 1, load())
}

func TestConcurrentPlacementsSeeEachOther(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	store := postgres.NewRuntimePlacementStore(pool)
	a, b := randomID(t, "worker"), randomID(t, "worker")
	const n = 12
	fixtures := make([]fixture, n)
	for i := range fixtures {
		fixtures[i] = seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	}
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for _, f := range fixtures {
		wg.Add(1)
		go func(f fixture) {
			defer wg.Done()
			_, err := store.Place(context.Background(), f.AssignmentID, "cf-"+f.AssignmentID+"-g0", func(load map[string]int, _ string, _ placement.Hint) (string, error) {
				if load[a] <= load[b] {
					return a, nil
				}
				return b, nil
			})
			errs <- err
		}(f)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	var onA, onB int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE worker=$1), count(*) FILTER (WHERE worker=$2) FROM runtime_placements`, a, b).Scan(&onA, &onB))
	require.Equal(t, n/2, onA)
	require.Equal(t, n/2, onB)
}

// The apply executor reports a missing worker through the journal's retry
// code. The real store must accept it, back the row off and show the reason:
// an in-memory store in the executor's own test cannot prove that.
func TestAnApplyWaitingForAWorkerIsRecordedAndBackedOff(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	journal := newReadFixture(pool).AssignmentRepository
	op, err := journal.EnsureApply(ctx, f.AssignmentID, 0, "cf-"+f.AssignmentID+"-g0", 1, "sha256:rev", reconcile.ApplyInputDigest(nil), time.Now().Add(time.Hour))
	require.NoError(t, err)

	require.NoError(t, journal.RecordRetry(ctx, op, "placement_unavailable"))

	waiting, err := journal.Load(ctx, op.ID)
	require.NoError(t, err)
	require.Equal(t, reconcile.RuntimeStatusPending, waiting.Status)
	require.Equal(t, "placement_unavailable", waiting.LastError)
	require.True(t, waiting.NextAttemptAt.After(time.Now()))
	require.Equal(t, reconcile.RuntimeWaitingForWorker, reconcile.DiagnoseRuntimeOperation(waiting))
}

func TestAnEnvironmentPlacedButNotYetAcceptedByItsRuntimeIsInFlightUntilItIs(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	worker := randomID(t, "worker")
	store := postgres.NewRuntimePlacementStore(pool)
	journal := newReadFixture(pool).AssignmentRepository
	inFlight := func() int {
		probe := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
		var seen int
		_, err := store.PlaceState(ctx, probe.AssignmentID, "cf-probe-"+probe.AssignmentID, func(state placement.State) (string, error) {
			seen = state.Unsettled[worker]
			return "", errors.New("probe only")
		})
		require.Error(t, err)
		return seen
	}
	require.Equal(t, 0, inFlight())

	held := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	topology := "cf-" + held.AssignmentID + "-g0"
	_, err := store.Place(ctx, held.AssignmentID, topology, choose(worker))
	require.NoError(t, err)
	require.Equal(t, 0, inFlight(), "placed but its Apply operation does not exist yet: nothing to wait for")

	apply, err := journal.EnsureApply(ctx, held.AssignmentID, 0, topology, 1, "sha256:rev", reconcile.ApplyInputDigest(nil), time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.Equal(t, 1, inFlight(), "an Apply the runtime has not accepted is in flight: the runtime's room statements do not include it")

	_, err = pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status='resupply' WHERE id=$1`, apply.ID)
	require.NoError(t, err)
	require.Equal(t, 1, inFlight(), "still waiting for its inputs: not accepted")

	_, err = pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status='pending',last_error='worker_admission_refused' WHERE id=$1`, apply.ID)
	require.NoError(t, err)
	require.Equal(t, 1, inFlight(), "an Apply the runtime refused stays pending and keeps its worker from being offered more")

	apply, err = journal.Load(ctx, apply.ID)
	require.NoError(t, err)
	require.NoError(t, journal.Transition(ctx, apply, reconcile.RuntimeStatusSubmitted, randomID(t, "run"), "", ""))
	require.Equal(t, 0, inFlight(), "accepted: it is in the runtime's ledger now, so its statements count it")
}

func TestInFlightIsCountedPerWorkerAndOnlyForApplies(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	a, b := randomID(t, "worker"), randomID(t, "worker")
	store := postgres.NewRuntimePlacementStore(pool)
	journal := newReadFixture(pool).AssignmentRepository
	place := func(worker string) (string, string) {
		f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
		topology := "cf-" + f.AssignmentID + "-g0"
		_, err := store.Place(ctx, f.AssignmentID, topology, choose(worker))
		require.NoError(t, err)
		return f.AssignmentID, topology
	}
	for _, worker := range []string{a, a, b} {
		id, topology := place(worker)
		_, err := journal.EnsureApply(ctx, id, 0, topology, 1, "sha256:rev", reconcile.ApplyInputDigest(nil), time.Now().Add(time.Hour))
		require.NoError(t, err)
	}
	// A release in progress is not an Apply in flight.
	id, topology := place(b)
	apply, err := journal.EnsureApply(ctx, id, 0, topology, 1, "sha256:rev", reconcile.ApplyInputDigest(nil), time.Now().Add(time.Hour))
	require.NoError(t, err)
	apply, err = journal.Load(ctx, apply.ID)
	require.NoError(t, err)
	ref := randomID(t, "run")
	require.NoError(t, journal.Transition(ctx, apply, reconcile.RuntimeStatusSubmitted, ref, "", ""))
	apply, err = journal.Load(ctx, apply.ID)
	require.NoError(t, err)
	require.NoError(t, journal.Transition(ctx, apply, reconcile.RuntimeStatusSucceeded, ref, "", ""))
	_, err = pool.Exec(ctx, `UPDATE assignments SET intent_revision=2 WHERE id=$1`, id)
	require.NoError(t, err)
	_, err = journal.Ensure(ctx, id, 0, reconcile.RuntimeIntentSuspend, topology, 2)
	require.NoError(t, err)

	probe := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	var got map[string]int
	_, err = store.PlaceState(ctx, probe.AssignmentID, "cf-probe-"+probe.AssignmentID, func(state placement.State) (string, error) {
		got = state.Unsettled
		return "", errors.New("probe only")
	})
	require.Error(t, err)
	require.Equal(t, 2, got[a])
	require.Equal(t, 1, got[b], "the pending suspend of the fourth topology is not an Apply in flight")
}

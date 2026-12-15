package postgres_test

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"strconv"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// The provider catalog currently confirms absence. A reset
// still needs its own exact-revision suspension record before generation cutover.
type absentResetRuntime struct{ resetRuntime }

func (r *absentResetRuntime) ObserveReleaseAbsence(_ context.Context, name string) (bool, error) {
	return !r.ready[name], nil
}

func TestResetBeforeFirstApplyPersistsSuspensionAndAdvances(t *testing.T) {
	testResetBeforeFirstApply(t, false)
}

func TestResetAfterApplyWaitsForPlacementDoesNotSubmitOldGeneration(t *testing.T) {
	testResetBeforeFirstApply(t, true)
}

func testResetBeforeFirstApply(t *testing.T, waitingForPlacement bool) {
	t.Helper()
	pool, f, _, red, _ := resetFixture(t, "offensive", 2, 0)
	ctx := t.Context()
	key := []byte("reset-absence-test-key")
	name, err := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 0)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET topology_name=$2,sysbox_revision='revision',outcome=NULL WHERE id=$1`, f.AssignmentID, name)
	require.NoError(t, err)
	store := postgres.NewAssignmentRepository(pool).WithFlagKey(key)
	var pending reconcile.RuntimeOperation
	if waitingForPlacement {
		current, err := store.GetAssignment(ctx, f.AssignmentID)
		require.NoError(t, err)
		index, err := store.ReserveSubnet(ctx, f.AssignmentID, 0)
		require.NoError(t, err)
		pending, err = store.EnsureApply(ctx, f.AssignmentID, 0, name, current.Assignment.IntentRevision, "revision",
			reconcile.ApplyInputDigest(map[string]string{"team_index": strconv.Itoa(index)}), time.Now().Add(-time.Minute))
		require.NoError(t, err)
	}
	request, err := store.Admit(ctx, f.AssignmentID, "reset-before-apply", "restart preparation", red, reset.Placement{})
	require.NoError(t, err)
	require.NoError(t, store.AdvanceRequest(ctx, request.ID, time.Now().Add(time.Minute)))
	runtime := &absentResetRuntime{resetRuntime{ready: map[string]bool{}}}
	loop := reconcile.NewLoop(resetOneStore{store, f.AssignmentID}, runtime, reconcile.ClockFunc(time.Now), key).
		CoordinateResources(coordination.NewResources()).WithRuntimeOperations(store, runtime, runtime).WithApplyOperations(store, runtime)
	for range 3 {
		_, err = loop.RunRound(ctx)
		require.NoError(t, err)
	}
	var recorded bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM assignment_runtime_operations o JOIN assignments a ON a.id=o.assignment_id WHERE a.id=$1 AND o.generation=a.generation AND o.intent='suspend' AND o.intent_revision=a.suspend_revision AND o.status='succeeded')`, f.AssignmentID).Scan(&recorded))
	require.True(t, recorded, "reset cleanup must preserve the exact suspension revision even without provider work")
	require.Empty(t, runtime.applies, "a superseded Apply must never reach the worker")
	if waitingForPlacement {
		completed, err := store.Load(ctx, pending.ID)
		require.NoError(t, err)
		require.Equal(t, reconcile.RuntimeStatusHandedOff, completed.Status)
	}
	require.NoError(t, store.AdvanceRequest(ctx, request.ID, time.Now().Add(time.Minute)))
	updated, err := store.Request(ctx, request.ID, red)
	require.NoError(t, err)
	require.Equal(t, "rebuilding", updated.Status)
	require.NotNil(t, updated.NewGeneration)
	require.Equal(t, 1, *updated.NewGeneration)
}

package postgres_test

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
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
	pool, f, _, red, _ := resetFixture(t, "offensive", 2, 0)
	ctx := t.Context()
	key := []byte("reset-absence-test-key")
	name, err := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 0)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET topology_name=$2,sysbox_revision='revision',outcome=NULL WHERE id=$1`, f.AssignmentID, name)
	require.NoError(t, err)
	store := postgres.NewAssignmentRepository(pool).WithFlagKey(key)
	request, err := store.Admit(ctx, f.AssignmentID, "reset-before-apply", "restart preparation", red, reset.Placement{})
	require.NoError(t, err)
	require.NoError(t, store.AdvanceRequest(ctx, request.ID, time.Now().Add(time.Minute)))
	runtime := &absentResetRuntime{resetRuntime{ready: map[string]bool{}}}
	loop := reconcile.NewLoop(resetOneStore{store, f.AssignmentID}, runtime, reconcile.ClockFunc(time.Now), key).
		CoordinateResources(coordination.NewResources()).WithRuntimeOperations(store, runtime, runtime).WithApplyOperations(store, runtime)
	for range 2 {
		_, err = loop.RunRound(ctx)
		require.NoError(t, err)
	}
	var recorded bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM assignment_runtime_operations o JOIN assignments a ON a.id=o.assignment_id WHERE a.id=$1 AND o.generation=a.generation AND o.intent='suspend' AND o.intent_revision=a.suspend_revision AND o.status='succeeded')`, f.AssignmentID).Scan(&recorded))
	require.True(t, recorded, "reset cleanup must preserve the exact suspension revision even without provider work")
	require.NoError(t, store.AdvanceRequest(ctx, request.ID, time.Now().Add(time.Minute)))
	updated, err := store.Request(ctx, request.ID, red)
	require.NoError(t, err)
	require.Equal(t, "rebuilding", updated.Status)
	require.NotNil(t, updated.NewGeneration)
	require.Equal(t, 1, *updated.NewGeneration)
}

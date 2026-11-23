package postgres_test

import (
	"fmt"
	"math/rand/v2"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/workerregistry"
	"github.com/stretchr/testify/require"
)

// retirement is a registry where one worker holds the stranded generation from strand(): placed, suspend failed, and
// one revoked peer still registered. Other tests in this database also place topologies on worker-b, so every test
// here gets a worker name of its own.
type retirement struct {
	stranded
	store    *postgres.WorkerStore
	name     string
	evidence reset.ResidueEvidence
}

func retiring(t *testing.T, state workerregistry.State) retirement {
	t.Helper()
	x := strand(t)
	ctx := t.Context()
	name := randomID(t, "worker")
	// Endpoints are unique across the registry, and earlier runs may have left rows behind.
	host := fmt.Sprintf("10.%d.%d.%d", 100+rand.IntN(100), rand.IntN(250), 2+rand.IntN(250))
	_, err := x.pool.Exec(ctx, `UPDATE runtime_placements SET worker=$2 WHERE topology=$1`, x.topology, name)
	require.NoError(t, err)
	// The fixture journals its operations under the assignment's topology name; liveLoad reads them by the
	// placed topology, which is what the real runtime writes.
	_, err = x.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET topology=$2 WHERE assignment_id=$1 AND generation=0`, x.f.AssignmentID, x.topology)
	require.NoError(t, err)
	store, err := postgres.NewWorkerStore(x.pool, masterOne)
	require.NoError(t, err)
	require.NoError(t, store.Insert(ctx, workerEntry(name, host, workerregistry.Pending), "admin:1"))
	require.NoError(t, store.SetState(ctx, name, workerregistry.Active, "up", "admin:1", 0))
	if state == workerregistry.Cordoned {
		require.NoError(t, store.SetState(ctx, name, workerregistry.Cordoned, "drain", "admin:1", 0))
	}
	return retirement{x, store, name, reset.ResidueEvidence{Worker: name, Probe: "capability probe failed: connection refused"}}
}

func (r retirement) release(t *testing.T) {
	t.Helper()
	_, err := r.pool.Exec(t.Context(), `UPDATE assignment_runtime_operations SET status='succeeded' WHERE assignment_id=$1 AND generation=0`, r.f.AssignmentID)
	require.NoError(t, err)
}

func (r retirement) deregister(t *testing.T) {
	t.Helper()
	_, err := r.pool.Exec(t.Context(), `UPDATE access_leases SET deregistered_at=now() WHERE assignment_id=$1 AND deregistered_at IS NULL`, r.f.AssignmentID)
	require.NoError(t, err)
}

func (r retirement) state(t *testing.T) string {
	t.Helper()
	var s string
	require.NoError(t, r.pool.QueryRow(t.Context(), `SELECT state FROM workers WHERE name=$1`, r.name).Scan(&s))
	return s
}

func TestOnlyACordonedWorkerCanBeRetired(t *testing.T) {
	r := retiring(t, workerregistry.Active)
	r.release(t)
	r.deregister(t)
	_, err := r.store.Retire(t.Context(), r.name, "decommissioned", "admin:1", false)
	require.ErrorIs(t, err, postgres.ErrWorkerTransition, "an active worker is still taking new environments")
	require.Equal(t, "active", r.state(t))
	_, err = r.store.Retire(t.Context(), "worker-nobody", "decommissioned", "admin:1", false)
	require.ErrorIs(t, err, postgres.ErrWorkerNotFound)
}

func TestAWorkerThatStillHoldsAnUnreleasedTopologyIsNotRetired(t *testing.T) {
	r := retiring(t, workerregistry.Cordoned)
	_, err := r.store.Retire(t.Context(), r.name, "decommissioned", "admin:1", false)
	require.ErrorIs(t, err, postgres.ErrWorkerNotDrained)
	require.Equal(t, "cordoned", r.state(t))
}

func TestARegisteredPeerOnTheWorkerBlocksRetirementEvenAfterRelease(t *testing.T) {
	r := retiring(t, workerregistry.Cordoned)
	r.release(t)
	_, err := r.store.Retire(t.Context(), r.name, "decommissioned", "admin:1", false)
	require.ErrorIs(t, err, postgres.ErrWorkerNotDrained, "the gateway on that worker still has the peer")
	r.deregister(t)
	carried, err := r.store.Retire(t.Context(), r.name, "decommissioned", "admin:1", false)
	require.NoError(t, err)
	require.Zero(t, carried)
	require.Equal(t, "retired", r.state(t))
}

func TestResidueIsCarriedOnlyWhenAskedAndOnlyWhenAcknowledged(t *testing.T) {
	r := retiring(t, workerregistry.Cordoned)
	ctx := t.Context()
	_, err := r.store.Retire(ctx, r.name, "lost", "admin:1", true)
	require.ErrorIs(t, err, postgres.ErrWorkerNotDrained, "asking to carry residue does not excuse a generation nobody acknowledged")
	require.NoError(t, r.s.AcknowledgeResidue(ctx, r.f.AssignmentID, 0, r.admin, "gone", r.evidence))
	_, err = r.store.Retire(ctx, r.name, "lost", "admin:1", false)
	require.ErrorIs(t, err, postgres.ErrWorkerNotDrained, "an acknowledged generation is still residue unless the operator says to carry it")
	carried, err := r.store.Retire(ctx, r.name, "lost", "admin:1", true)
	require.NoError(t, err)
	require.Equal(t, 1, carried)
	require.Equal(t, "retired", r.state(t))
	var unresolved int
	require.NoError(t, r.pool.QueryRow(ctx, `SELECT count(*) FROM assignment_generations WHERE assignment_id=$1 AND generation=0 AND residue_resolved_at IS NULL`, r.f.AssignmentID).Scan(&unresolved))
	require.Equal(t, 1, unresolved, "carrying residue does not mark it resolved: only the worker's own evidence does")
}

func TestARetiredWorkerIsFinalAndItsNameIsNeverRegisteredAgain(t *testing.T) {
	r := retiring(t, workerregistry.Cordoned)
	r.release(t)
	r.deregister(t)
	_, err := r.store.Retire(t.Context(), r.name, "decommissioned", "admin:1", false)
	require.NoError(t, err)
	require.ErrorIs(t, r.store.Insert(t.Context(), workerEntry(r.name, "10.0.0.9", workerregistry.Pending), "admin:1"), postgres.ErrWorkerExists)
	require.ErrorIs(t, r.store.SetState(t.Context(), r.name, workerregistry.Active, "back", "admin:1", 0), postgres.ErrWorkerTransition)
	_, err = r.store.Retire(t.Context(), r.name, "again", "admin:1", false)
	require.ErrorIs(t, err, postgres.ErrWorkerTransition)
}

func TestRetirementNeedsAReasonAndAnActor(t *testing.T) {
	r := retiring(t, workerregistry.Cordoned)
	r.release(t)
	r.deregister(t)
	_, err := r.store.Retire(t.Context(), r.name, "", "admin:1", false)
	require.Error(t, err)
	_, err = r.store.Retire(t.Context(), r.name, "why", "", false)
	require.Error(t, err)
	require.Equal(t, "cordoned", r.state(t))
}

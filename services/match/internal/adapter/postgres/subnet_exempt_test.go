package postgres_test

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/workerregistry"
	"github.com/stretchr/testify/require"
)

// lostInventory answers for the hosts that are up and reports the named ones that are not.
type lostInventory struct{ down []string }

func (l lostInventory) Read(context.Context) ([]int, []string, error) { return nil, l.down, nil }

func TestAWorkerThatAnAdministratorAcknowledgedIsDoneWithoutAndOthersAreNot(t *testing.T) {
	r := retiring(t, workerregistry.Cordoned)
	ctx := t.Context()
	got, err := r.s.NonExemptSources(ctx, []string{r.name})
	require.NoError(t, err)
	require.Equal(t, []string{r.name}, got, "a worker nobody has given up on must answer")
	require.NoError(t, r.s.AcknowledgeResidue(ctx, r.f.AssignmentID, 0, r.admin, "gone", r.evidence))
	got, err = r.s.NonExemptSources(ctx, []string{r.name})
	require.NoError(t, err)
	require.Empty(t, got, "an acknowledged, unresolved residue excuses its worker")
	got, err = r.s.NonExemptSources(ctx, []string{r.name, "worker-nobody-knows"})
	require.NoError(t, err)
	require.Equal(t, []string{"worker-nobody-knows"}, got, "only the acknowledged worker is excused, not the one named next to it")

	r.release(t)
	r.deregister(t)
	n, err := r.s.ResolveResidues(ctx)
	require.NoError(t, err)
	require.GreaterOrEqual(t, n, 1)
	got, err = r.s.NonExemptSources(ctx, []string{r.name})
	require.NoError(t, err)
	require.Equal(t, []string{r.name}, got, "once the worker's own evidence resolved the residue it must answer again")
}

func TestARetiredWorkerIsDoneWithoutAndACordonedOneIsNot(t *testing.T) {
	r := retiring(t, workerregistry.Cordoned)
	ctx := t.Context()
	got, err := r.s.NonExemptSources(ctx, []string{r.name})
	require.NoError(t, err)
	require.Equal(t, []string{r.name}, got, "a cordoned worker still runs environments whose networks must be counted")
	r.release(t)
	r.deregister(t)
	_, err = r.store.Retire(ctx, r.name, "decommissioned", "admin:1", false)
	require.NoError(t, err)
	got, err = r.s.NonExemptSources(ctx, []string{r.name})
	require.NoError(t, err)
	require.Empty(t, got)
}

func TestTheResetGoesOnWhileTheLostWorkersInventoryCannotBeReadButNotBefore(t *testing.T) {
	r := retiring(t, workerregistry.Cordoned)
	ctx := t.Context()
	_, err := r.pool.Exec(ctx, `INSERT INTO assignment_subnets(assignment_id,generation,subnet_index)
 SELECT $1,0,c FROM generate_series(0,500) c WHERE NOT EXISTS(SELECT 1 FROM assignment_subnets s WHERE s.subnet_index=c AND s.released_at IS NULL) LIMIT 1`, r.f.AssignmentID)
	require.NoError(t, err)
	r.s.WithSubnetInventory(lostInventory{down: []string{r.name}})
	advance := func() error { return r.s.AdvanceRequest(ctx, r.request, time.Now().Add(time.Minute)) }

	require.NoError(t, advance())
	require.Equal(t, 0, r.generation(t), "no acknowledgement: the barriers hold, nothing is allocated for a new generation")

	require.NoError(t, r.s.AcknowledgeResidue(ctx, r.f.AssignmentID, 0, r.admin, "gone", r.evidence))
	require.NoError(t, advance())
	require.Equal(t, 1, r.generation(t), "acknowledged: the lost worker's inventory is no longer awaited")
	var index int
	require.NoError(t, r.pool.QueryRow(ctx, `SELECT subnet_index FROM assignment_subnets WHERE assignment_id=$1 AND generation=1`, r.f.AssignmentID).Scan(&index))
	var held int
	require.NoError(t, r.pool.QueryRow(ctx, `SELECT count(*) FROM assignment_subnets WHERE assignment_id=$1 AND generation=0 AND released_at IS NULL AND subnet_index<>$2`, r.f.AssignmentID, index).Scan(&held))
	require.Equal(t, 1, held, "the old generation's slot stays held and differs from the new one")
}

func TestAnOrdinaryWorkerThatDoesNotAnswerStillStopsAllocation(t *testing.T) {
	r := retiring(t, workerregistry.Cordoned)
	ctx := t.Context()
	r.s.WithSubnetInventory(lostInventory{down: []string{r.name}})
	require.NoError(t, r.s.AcknowledgeResidue(ctx, r.f.AssignmentID, 0, r.admin, "gone", r.evidence))
	// A different, healthy-looking worker that nobody gave up on is the one that fails to answer.
	r.s.WithSubnetInventory(lostInventory{down: []string{"worker-somebody-else"}})
	err := r.s.AdvanceRequest(ctx, r.request, time.Now().Add(time.Minute))
	require.Error(t, err)
	require.ErrorContains(t, err, "worker-somebody-else")
	require.Equal(t, 0, r.generation(t))
}

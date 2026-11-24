package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

// Real database/journal with a bounded provider fake; not a real Sysbox E2E.
type resetRuntime struct {
	ready   map[string]bool
	applies []reconcile.ApplyRequest
	lose    bool
}

func (r *resetRuntime) Observe(_ context.Context, name string) (*campaign.TopologyStatus, error) {
	if r.ready[name] {
		return &campaign.TopologyStatus{Name: name, Phase: campaign.PhaseReady, Conditions: []campaign.Condition{{Type: campaign.ConditionReady, Status: campaign.ConditionTrue}}}, nil
	}
	return nil, nil
}
func (r *resetRuntime) ObserveReleaseAbsence(_ context.Context, name string) (bool, error) {
	return !r.ready[name], nil
}
func (r *resetRuntime) ListManaged(context.Context, string) ([]string, error) { return nil, nil }
func (r *resetRuntime) SubmitDestroy(_ context.Context, d reconcile.DestroyRequest) (reconcile.OperationReceipt, error) {
	delete(r.ready, d.Topology)
	return reconcile.OperationReceipt{ExternalRef: d.OperationKey}, nil
}
func (r *resetRuntime) ObserveOperation(_ context.Context, ref, top, key string) (reconcile.OperationObservation, error) {
	return reconcile.OperationObservation{ExternalRef: ref, Topology: top, OperationKey: key, State: reconcile.OperationStateSucceeded}, nil
}
func (r *resetRuntime) InspectResources(context.Context, string) ([]reconcile.RuntimeResource, error) {
	return nil, nil
}
func (r *resetRuntime) DeleteMetadata(context.Context, string) error { return nil }
func (r *resetRuntime) SubmitApply(_ context.Context, a reconcile.ApplyRequest) (reconcile.OperationReceipt, error) {
	r.applies = append(r.applies, a)
	r.ready[a.Topology] = true
	if r.lose {
		r.lose = false
		return reconcile.OperationReceipt{}, errors.New("receipt lost")
	}
	return reconcile.OperationReceipt{ExternalRef: a.OperationKey}, nil
}
func (r *resetRuntime) ObserveApply(ctx context.Context, ref, top, key string) (reconcile.OperationObservation, error) {
	return r.ObserveOperation(ctx, ref, top, key)
}

type resetOneStore struct {
	*postgres.AssignmentRepository
	id string
}

func (s resetOneStore) LoadActive(ctx context.Context) ([]reconcile.AssignmentRecord, error) {
	r, ok, e := s.LoadCandidate(ctx, s.id)
	if e != nil || !ok {
		return nil, e
	}
	return []reconcile.AssignmentRecord{r}, nil
}

type resetPeerBarrier struct{ fail bool }

func (p *resetPeerBarrier) RevokeForReset(context.Context, string) error {
	if p.fail {
		return errors.New("peer unavailable")
	}
	return nil
}
func TestResetWorkerAndJournalRecoverAfterEveryStep(t *testing.T) {
	pool, f, _, red, _ := resetFixture(t, "offensive", 2, 0)
	ctx := t.Context()
	key := []byte("test-reset-journal-key")
	oldTop, e := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 0)
	require.NoError(t, e)
	_, e = pool.Exec(ctx, `UPDATE assignments SET topology_name=$2,sysbox_revision='revision',outcome='ready' WHERE id=$1`, f.AssignmentID, oldTop)
	require.NoError(t, e)
	s := postgres.NewAssignmentRepository(pool).WithFlagKey(key)
	request, e := s.Admit(ctx, f.AssignmentID, "restart", "broken", red, reset.Placement{})
	require.NoError(t, e)
	runtime := &resetRuntime{ready: map[string]bool{oldTop: true}, lose: true}
	barrier := &resetPeerBarrier{}
	for step := 0; step < 30; step++ {
		// All application objects are discarded after each step; only DB/provider facts survive.
		s = postgres.NewAssignmentRepository(pool).WithFlagKey(key)
		worker := reset.New(s, reset.ClockFunc(time.Now), time.Minute).CoordinateWith(coordination.NewKeyed()).WithAccessRevocation(barrier)
		if step == 1 {
			barrier.fail = true
			require.Error(t, worker.RecoverRequests(ctx))
			barrier.fail = false
		}
		require.NoError(t, worker.RecoverRequests(ctx))
		loop := reconcile.NewLoop(resetOneStore{s, f.AssignmentID}, runtime, reconcile.ClockFunc(time.Now), key).CoordinateResources(coordination.NewResources()).WithWorkers(1).WithRuntimeOperations(s, runtime, runtime).WithApplyOperations(s, runtime)
		_, e = loop.RunRound(ctx)
		if e != nil {
			require.ErrorContains(t, e, "receipt lost")
		}
		// Tests advance the retry clock only in their own disposable fixture.
		_, e = pool.Exec(ctx, `UPDATE assignment_runtime_operations SET next_attempt_at=now() WHERE assignment_id=$1`, f.AssignmentID)
		require.NoError(t, e)
		current, e := s.Request(ctx, request.ID, red)
		require.NoError(t, e)
		if current.Status == "succeeded" {
			break
		}
	}
	result, e := s.Request(ctx, request.ID, red)
	require.NoError(t, e)
	require.Equal(t, "succeeded", result.Status)
	a, e := s.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, e)
	require.Equal(t, 1, a.Assignment.Generation)
	require.Len(t, runtime.applies, 2)
	require.Equal(t, runtime.applies[0], runtime.applies[1], "lost receipt must replay identical operation/payload/deadline")
}
func TestResetGenerationEventFailureRollsBackRequestAndInstances(t *testing.T) {
	pool, f, _, red, _ := resetFixture(t, "offensive", 2, 0)
	ctx := t.Context()
	s := postgres.NewAssignmentRepository(pool)
	r, e := s.Admit(ctx, f.AssignmentID, "fault", "reason", red, reset.Placement{})
	require.NoError(t, e)
	require.NoError(t, s.AdvanceRequest(ctx, r.ID, time.Now().Add(time.Minute)))
	_, e = pool.Exec(ctx, `UPDATE assignments SET suspend_pending=false WHERE id=$1`, f.AssignmentID)
	require.NoError(t, e)
	_, e = pool.Exec(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent_revision,intent,topology,operation_key,status) SELECT id,0,suspend_revision,'suspend',topology_name,'reset-fault-'||id,'succeeded' FROM assignments WHERE id=$1`, f.AssignmentID)
	require.NoError(t, e)
	function := "fail_reset_" + fmt.Sprint(time.Now().UnixNano())
	_, e = pool.Exec(ctx, fmt.Sprintf(`CREATE FUNCTION %s() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF NEW.assignment_id='%s' AND NEW.reason='reset_generation_committed' THEN RAISE EXCEPTION 'injected reset event failure'; END IF; RETURN NEW; END $$; CREATE TRIGGER %s BEFORE INSERT ON assignment_events FOR EACH ROW EXECUTE FUNCTION %s()`, function, f.AssignmentID, function, function))
	require.NoError(t, e)
	defer pool.Exec(context.Background(), fmt.Sprintf(`DROP TRIGGER %s ON assignment_events; DROP FUNCTION %s()`, function, function))
	require.ErrorContains(t, s.AdvanceRequest(ctx, r.ID, time.Now().Add(time.Minute)), "injected reset event failure")
	a, e := s.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, e)
	require.Zero(t, a.Assignment.Generation)
	current, e := s.Request(ctx, r.ID, red)
	require.NoError(t, e)
	require.Equal(t, "running", current.Status)
	require.Nil(t, current.NewGeneration)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignment_generations WHERE assignment_id=$1 AND generation=1`, f.AssignmentID).Scan(&count))
	require.Zero(t, count)
}

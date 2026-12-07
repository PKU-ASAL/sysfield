package postgres_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/canary"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

var down = reset.ResidueEvidence{Worker: "worker-b", Probe: "capability probe failed: connection refused"}

// strandedReset is a reset whose old generation sits on a worker that has stopped answering: the request is
// running, the old topology is placed on worker-b, its suspend never finished, and one revoked peer is still
// registered on that worker's gateway.
type stranded struct {
	pool     *pgxpool.Pool
	f        fixture
	s        *postgres.AssignmentRepository
	admin    identity.Principal
	red      identity.Principal
	request  string
	topology string
}

func strand(t *testing.T) stranded {
	t.Helper()
	pool, f, admin, red, _ := resetFixture(t, "offensive", 3, 0)
	ctx := t.Context()
	s := postgres.NewAssignmentRepository(pool)
	r, err := s.Admit(ctx, f.AssignmentID, "stuck", "worker lost", admin, reset.Placement{})
	require.NoError(t, err)
	require.NoError(t, s.AdvanceRequest(ctx, r.ID, time.Now().Add(time.Minute)))
	var topology string
	require.NoError(t, pool.QueryRow(ctx, `SELECT topology FROM assignment_generations WHERE assignment_id=$1 AND generation=0`, f.AssignmentID).Scan(&topology))
	_, err = pool.Exec(ctx, `INSERT INTO runtime_placements(topology,assignment_id,worker) VALUES($1,$2,'worker-b')`, topology, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent_revision,intent,topology,operation_key,status,attempts)
 SELECT id,generation,suspend_revision,'suspend',topology_name,'stuck-'||id,'failed',9 FROM assignments WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO access_leases(assignment_id,peer_id,granted_at,expires_at,revoked_at,tunnel_ip,generation,destination_cidrs,topology)
 VALUES($1,$2,now(),now()+interval '1 hour',now(),(SELECT inet '100.64.0.0'+c FROM generate_series(2,254) c WHERE NOT EXISTS(SELECT 1 FROM access_leases l WHERE l.deregistered_at IS NULL AND l.tunnel_ip=inet '100.64.0.0'+c) ORDER BY random() LIMIT 1),0,ARRAY['10.9.0.0/24'],$3)`, f.AssignmentID, randomID(t, "peer"), topology)
	require.NoError(t, err)
	t.Cleanup(func() {
		// Leases are unique across the whole table, so a test must not leave live ones behind.
		_, _ = pool.Exec(context.Background(), `UPDATE access_leases SET deregistered_at=now() WHERE assignment_id=$1 AND deregistered_at IS NULL`, f.AssignmentID)
	})
	return stranded{pool, f, s, admin, red, r.ID, topology}
}

func (x stranded) advance(t *testing.T) {
	t.Helper()
	require.NoError(t, x.s.AdvanceRequest(t.Context(), x.request, time.Now().Add(time.Minute)))
}

func (x stranded) generation(t *testing.T) int {
	t.Helper()
	a, err := x.s.GetAssignment(t.Context(), x.f.AssignmentID)
	require.NoError(t, err)
	return a.Assignment.Generation
}

func TestWithoutAnAcknowledgementAWorkerThatCannotBeReachedKeepsTheResetWaiting(t *testing.T) {
	x := strand(t)
	for i := 0; i < 3; i++ {
		x.advance(t)
	}
	require.Zero(t, x.generation(t), "the three barriers are unchanged: an unfinished operation, a live peer and no proof of suspend")
	r, err := x.s.Request(t.Context(), x.request, x.admin)
	require.NoError(t, err)
	require.Equal(t, "running", r.Status)
}

func TestEachBarrierStillHoldsOnItsOwnAfterTheAcknowledgement(t *testing.T) {
	// The acknowledgement forgives only the stranded generation's own leftovers. Anything else that is unfinished
	// on the assignment still has to finish first.
	for name, other := range map[string]string{
		"another generation has an unfinished operation": `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent_revision,intent,topology,operation_key,status) VALUES($1,7,1,'destroy','elsewhere-'||$1,'other-op-'||$1,'running')`,
		"a live peer of another generation":              `INSERT INTO access_leases(assignment_id,peer_id,granted_at,expires_at,revoked_at,tunnel_ip,generation,destination_cidrs) VALUES($1,'peer-other-'||$1,now(),now()+interval '1 hour',now(),(SELECT inet '100.64.0.0'+c FROM generate_series(2,254) c WHERE NOT EXISTS(SELECT 1 FROM access_leases l WHERE l.deregistered_at IS NULL AND l.tunnel_ip=inet '100.64.0.0'+c) ORDER BY random() LIMIT 1),5,ARRAY['10.9.1.0/24'])`,
	} {
		t.Run(name, func(t *testing.T) {
			x := strand(t)
			require.NoError(t, x.s.AcknowledgeResidue(t.Context(), x.f.AssignmentID, 0, x.admin, "worker-b is gone", down))
			_, err := x.pool.Exec(t.Context(), other, x.f.AssignmentID)
			require.NoError(t, err)
			for i := 0; i < 3; i++ {
				x.advance(t)
			}
			require.Zero(t, x.generation(t), "an unrelated leftover must still block the new generation")
		})
	}
}

func TestAnAcknowledgedGenerationLetsTheResetCutOverWithoutFakingRelease(t *testing.T) {
	x := strand(t)
	ctx := t.Context()
	require.NoError(t, x.s.AcknowledgeResidue(ctx, x.f.AssignmentID, 0, x.admin, "worker-b was powered off", down))
	for i := 0; i < 3; i++ {
		x.advance(t)
	}
	require.Equal(t, 1, x.generation(t), "the reset moves on to a new generation")
	r, err := x.s.Request(ctx, x.request, x.admin)
	require.NoError(t, err)
	require.Equal(t, "rebuilding", r.Status)

	var pending bool
	require.NoError(t, x.pool.QueryRow(ctx, `SELECT suspend_pending FROM assignments WHERE id=$1`, x.f.AssignmentID).Scan(&pending))
	require.False(t, pending, "the new generation is not held back by the old generation's suspend")

	// What was never proved must still look unproved.
	var op, lease, quarantineCleared, resolved, subnetReleased int
	require.NoError(t, x.pool.QueryRow(ctx, `SELECT count(*) FROM assignment_runtime_operations WHERE assignment_id=$1 AND generation=0 AND status<>'succeeded'`, x.f.AssignmentID).Scan(&op))
	require.NoError(t, x.pool.QueryRow(ctx, `SELECT count(*) FROM access_leases WHERE assignment_id=$1 AND generation=0 AND deregistered_at IS NULL`, x.f.AssignmentID).Scan(&lease))
	require.NoError(t, x.pool.QueryRow(ctx, `SELECT count(*) FROM assignment_generations WHERE assignment_id=$1 AND generation=0 AND quarantine_cleared_at IS NOT NULL`, x.f.AssignmentID).Scan(&quarantineCleared))
	require.NoError(t, x.pool.QueryRow(ctx, `SELECT count(*) FROM assignment_generations WHERE assignment_id=$1 AND generation=0 AND residue_resolved_at IS NOT NULL`, x.f.AssignmentID).Scan(&resolved))
	require.NoError(t, x.pool.QueryRow(ctx, `SELECT count(*) FROM assignment_subnets WHERE assignment_id=$1 AND generation=0 AND released_at IS NOT NULL`, x.f.AssignmentID).Scan(&subnetReleased))
	require.Equal(t, []int{1, 1, 0, 0, 0}, []int{op, lease, quarantineCleared, resolved, subnetReleased},
		"the operation is still unfinished, the peer still registered, the quarantine and subnet still held, and the residue unresolved")
}

func TestTheNewGenerationAvoidsTheWorkerThatWasLostUnlessTheAdministratorChoseOne(t *testing.T) {
	x := strand(t)
	require.NoError(t, x.s.AcknowledgeResidue(t.Context(), x.f.AssignmentID, 0, x.admin, "gone", down))
	for i := 0; i < 3; i++ {
		x.advance(t)
	}
	var mode, worker *string
	require.NoError(t, x.pool.QueryRow(t.Context(), `SELECT placement_mode,placement_worker FROM assignment_generations WHERE assignment_id=$1 AND generation=1`, x.f.AssignmentID).Scan(&mode, &worker))
	require.NotNil(t, mode)
	require.Equal(t, []string{"avoid", "worker-b"}, []string{*mode, *worker})
}

func TestAcknowledgementIsRefusedWhereItWouldBeAnExcuseNotARemedy(t *testing.T) {
	x := strand(t)
	ctx := t.Context()
	ack := func(p identity.Principal, generation int, e reset.ResidueEvidence) error {
		return x.s.AcknowledgeResidue(ctx, x.f.AssignmentID, generation, p, "reason", e)
	}
	require.ErrorIs(t, ack(x.red, 0, down), identity.ErrForbidden, "only an administrator")
	require.ErrorIs(t, ack(x.admin, 3, down), reset.ErrResidueNoWaitingReset, "no such generation, so no reset is waiting on it")
	require.ErrorIs(t, ack(x.admin, 0, reset.ResidueEvidence{Worker: "worker-a", Probe: "x"}), reset.ErrResidueWrongWorker, "the generation is not on that worker")
	require.Error(t, x.s.AcknowledgeResidue(ctx, x.f.AssignmentID, 0, x.admin, " ", down), "a reason is required")
	require.Error(t, ack(x.admin, 0, reset.ResidueEvidence{Worker: "worker-b"}), "what was observed is required")

	_, err := x.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status='succeeded' WHERE assignment_id=$1 AND generation=0`, x.f.AssignmentID)
	require.NoError(t, err)
	require.ErrorIs(t, ack(x.admin, 0, down), reset.ErrResidueNotNeeded, "once release is proved there is nothing to acknowledge")
}

func TestAcknowledgementNeedsAResetThatIsActuallyWaiting(t *testing.T) {
	pool, f, admin, _, _ := resetFixture(t, "offensive", 3, 0)
	s := postgres.NewAssignmentRepository(pool)
	ctx := t.Context()
	var topology string
	_, err := s.Admit(ctx, f.AssignmentID, "k", "reason", admin, reset.Placement{})
	require.NoError(t, err)
	// Admitted but not yet running: nothing is stranded yet.
	require.NoError(t, pool.QueryRow(ctx, `SELECT topology_name FROM assignments WHERE id=$1`, f.AssignmentID).Scan(&topology))
	_, err = pool.Exec(ctx, `INSERT INTO runtime_placements(topology,assignment_id,worker) VALUES($1,$2,'worker-b')`, topology, f.AssignmentID)
	require.NoError(t, err)
	require.ErrorIs(t, s.AcknowledgeResidue(ctx, f.AssignmentID, 0, admin, "reason", down), reset.ErrResidueNoWaitingReset)
}

func TestAcknowledgingTwiceChangesNothing(t *testing.T) {
	x := strand(t)
	ctx := t.Context()
	require.NoError(t, x.s.AcknowledgeResidue(ctx, x.f.AssignmentID, 0, x.admin, "first reason", down))
	require.NoError(t, x.s.AcknowledgeResidue(ctx, x.f.AssignmentID, 0, x.admin, "second reason", down))
	var by, reason string
	require.NoError(t, x.pool.QueryRow(ctx, `SELECT residue_acknowledged_by,residue_reason FROM assignment_generations WHERE assignment_id=$1 AND generation=0`, x.f.AssignmentID).Scan(&by, &reason))
	require.Equal(t, "first reason", reason, "the first acknowledgement is the record")
	var events int
	require.NoError(t, x.pool.QueryRow(ctx, `SELECT count(*) FROM assignment_events WHERE assignment_id=$1 AND reason='residue_acknowledged'`, x.f.AssignmentID).Scan(&events))
	require.Equal(t, 1, events)
}

func TestARecoveredWorkerResolvesTheResidueOnItsOwnAndOnlyThen(t *testing.T) {
	x := strand(t)
	ctx := t.Context()
	require.NoError(t, x.s.AcknowledgeResidue(ctx, x.f.AssignmentID, 0, x.admin, "gone", down))
	n, err := x.s.ResolveResidues(ctx)
	require.NoError(t, err)
	require.Zero(t, n, "nothing is resolved by time passing")
	_, err = x.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status='succeeded' WHERE assignment_id=$1 AND generation=0`, x.f.AssignmentID)
	require.NoError(t, err)
	n, err = x.s.ResolveResidues(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, n, "the worker's own release evidence resolves it")
	n, err = x.s.ResolveResidues(ctx)
	require.NoError(t, err)
	require.Zero(t, n)
	var events int
	require.NoError(t, x.pool.QueryRow(ctx, `SELECT count(*) FROM assignment_events WHERE assignment_id=$1 AND reason='residue_resolved'`, x.f.AssignmentID).Scan(&events))
	require.Equal(t, 1, events)
}

func TestTheGenerationsWithResidueAreReportedToTheReconcileLoop(t *testing.T) {
	x := strand(t)
	got, err := x.s.ResidueGenerations(t.Context(), x.f.AssignmentID)
	require.NoError(t, err)
	require.Empty(t, got)
	require.NoError(t, x.s.AcknowledgeResidue(t.Context(), x.f.AssignmentID, 0, x.admin, "gone", down))
	got, err = x.s.ResidueGenerations(t.Context(), x.f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, map[int]bool{0: true}, got)
}

// A submission is checked against the flags of the generation the assignment is in now. A flag taken from the old,
// unreleased environment must therefore be worth nothing once the new generation exists.
func TestAFlagFromTheStrandedGenerationIsRejectedAfterTheCutOver(t *testing.T) {
	x := strand(t)
	ctx := t.Context()
	key := []byte(strings.Repeat("k", 32))
	_, err := x.pool.Exec(ctx, `UPDATE assignments SET canary_variable='[{"name":"flag","value":100}]' WHERE id=$1`, x.f.AssignmentID)
	require.NoError(t, err)
	oldFlag, newFlag := canary.DeriveValue(key, x.f.AssignmentID, 0, "flag"), canary.DeriveValue(key, x.f.AssignmentID, 1, "flag")
	_, err = x.pool.Exec(ctx, `INSERT INTO flag_instances(assignment_id,generation,objective_key,derivation_version,digest) VALUES($1,0,'flag','generation-v1',$2)`,
		x.f.AssignmentID, string(canary.ComputeDigest(key, oldFlag)))
	require.NoError(t, err)
	// The cut-over derives the new generation's flags itself, so the repository needs the key.
	x.s = postgres.NewAssignmentRepository(x.pool).WithFlagKey(key)
	require.NoError(t, x.s.AcknowledgeResidue(ctx, x.f.AssignmentID, 0, x.admin, "gone", down))
	for i := 0; i < 3; i++ {
		x.advance(t)
	}
	require.Equal(t, 1, x.generation(t))
	_, err = x.pool.Exec(ctx, `UPDATE campaigns SET state='open',window_open_at=now()-interval '1 hour' WHERE id=$1`, x.f.CampaignID)
	require.NoError(t, err)
	service := scoring.New(postgres.NewScoringStore(x.pool), key)
	team := identity.Principal{Kind: identity.Team, SubjectID: x.f.TeamID, CampaignID: x.f.CampaignID, TeamID: x.f.TeamID}
	result, err := service.Submit(ctx, team, x.f.AssignmentID, string(oldFlag))
	require.NoError(t, err)
	require.Equal(t, "incorrect", result.Status, "the old generation's flag is not accepted for the new generation")
	result, err = service.Submit(ctx, team, x.f.AssignmentID, string(newFlag))
	require.NoError(t, err)
	require.Equal(t, "correct", result.Status)
}

// The cut-over needs all of: the suspend flag cleared, no unfinished operation, no live peer, and a suspend that
// succeeded. Each of these must still hold by itself when nobody has acknowledged anything.
func TestEveryBarrierToTheCutOverHoldsByItselfWithoutAnAcknowledgement(t *testing.T) {
	type tweak func(t *testing.T, x stranded)
	finish := func(t *testing.T, x stranded) { // everything done: operation succeeded, peer gone, flag cleared
		_, err := x.pool.Exec(t.Context(), `UPDATE assignment_runtime_operations SET status='succeeded' WHERE assignment_id=$1`, x.f.AssignmentID)
		require.NoError(t, err)
		_, err = x.pool.Exec(t.Context(), `UPDATE access_leases SET deregistered_at=now() WHERE assignment_id=$1`, x.f.AssignmentID)
		require.NoError(t, err)
		_, err = x.pool.Exec(t.Context(), `UPDATE assignments SET suspend_pending=false WHERE id=$1`, x.f.AssignmentID)
		require.NoError(t, err)
	}
	for name, spoil := range map[string]tweak{
		"the suspend flag is still set": func(t *testing.T, x stranded) {
			_, err := x.pool.Exec(t.Context(), `UPDATE assignments SET suspend_pending=true WHERE id=$1`, x.f.AssignmentID)
			require.NoError(t, err)
		},
		"an operation is unfinished": func(t *testing.T, x stranded) {
			_, err := x.pool.Exec(t.Context(), `UPDATE assignment_runtime_operations SET status='running' WHERE assignment_id=$1`, x.f.AssignmentID)
			require.NoError(t, err)
		},
		"a peer is still registered": func(t *testing.T, x stranded) {
			_, err := x.pool.Exec(t.Context(), `UPDATE access_leases SET deregistered_at=NULL WHERE assignment_id=$1`, x.f.AssignmentID)
			require.NoError(t, err)
		},
		"the suspend never succeeded": func(t *testing.T, x stranded) {
			_, err := x.pool.Exec(t.Context(), `UPDATE assignment_runtime_operations SET intent='destroy' WHERE assignment_id=$1`, x.f.AssignmentID)
			require.NoError(t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			x := strand(t)
			finish(t, x)
			spoil(t, x)
			for i := 0; i < 3; i++ {
				x.advance(t)
			}
			require.Zero(t, x.generation(t))
		})
	}
	x := strand(t)
	finish(t, x)
	for i := 0; i < 3; i++ {
		x.advance(t)
	}
	require.Equal(t, 1, x.generation(t), "with everything finished the normal cut-over still happens")
}

func TestTheCurrentGenerationDoesNotLookClosingBecauseOfTheStrandedOnesPeer(t *testing.T) {
	x := strand(t)
	ctx := t.Context()
	require.NoError(t, x.s.AcknowledgeResidue(ctx, x.f.AssignmentID, 0, x.admin, "gone", down))
	for i := 0; i < 3; i++ {
		x.advance(t)
	}
	row, err := x.s.GetAssignment(ctx, x.f.AssignmentID)
	require.NoError(t, err)
	require.False(t, row.Release.Closing, "the old generation's registered peer is not the new generation's teardown")
	// A revoked peer of the current generation that is still registered really is a teardown in progress.
	_, err = x.pool.Exec(ctx, `INSERT INTO access_leases(assignment_id,peer_id,granted_at,expires_at,revoked_at,tunnel_ip,generation,destination_cidrs)
 VALUES($1,'peer-current-'||$1,now(),now()+interval '1 hour',now(),(SELECT inet '100.64.0.0'+c FROM generate_series(2,254) c WHERE NOT EXISTS(SELECT 1 FROM access_leases l WHERE l.deregistered_at IS NULL AND l.tunnel_ip=inet '100.64.0.0'+c) ORDER BY random() LIMIT 1),1,ARRAY['10.9.2.0/24'])`, x.f.AssignmentID)
	require.NoError(t, err)
	row, err = x.s.GetAssignment(ctx, x.f.AssignmentID)
	require.NoError(t, err)
	require.True(t, row.Release.Closing)
}

func TestTheResetBarrierLeavesOutAStrandedPeerWhileEveryOtherPathStillSeesIt(t *testing.T) {
	x := strand(t)
	ctx := t.Context()
	access := postgres.NewAccessStore(x.pool)
	peers := func(f func() ([]string, error)) []string {
		got, err := f()
		require.NoError(t, err)
		return got
	}
	forReset := func() ([]string, error) { return access.RevokeLeaseForReset(ctx, x.f.AssignmentID) }
	general := func() ([]string, error) { return access.RevokeLease(ctx, x.f.AssignmentID) }
	require.Len(t, peers(forReset), 1, "before the acknowledgement the reset must see the unconfirmed peer")
	pending, err := access.PendingDeregistrationForAssignment(ctx, x.f.AssignmentID)
	require.NoError(t, err)
	require.Len(t, pending, 1)

	require.NoError(t, x.s.AcknowledgeResidue(ctx, x.f.AssignmentID, 0, x.admin, "gone", down))
	require.Empty(t, peers(forReset), "after it, the reset barrier does not wait for the stranded peer")
	pending, err = access.PendingDeregistrationForAssignment(ctx, x.f.AssignmentID)
	require.NoError(t, err)
	require.Empty(t, pending)
	require.Len(t, peers(general), 1, "pause and archive still confirm it")
	var deregistered *time.Time
	require.NoError(t, x.pool.QueryRow(ctx, `SELECT deregistered_at FROM access_leases WHERE assignment_id=$1 AND generation=0`, x.f.AssignmentID).Scan(&deregistered))
	require.Nil(t, deregistered, "it is still registered: acknowledging does not deregister anything")
}

func TestTheAdministratorsViewCanShowWhoAcknowledgedWhatAndWhenItIsResolved(t *testing.T) {
	x := strand(t)
	ctx := t.Context()
	none, err := x.s.ResidueRecords(ctx, x.f.AssignmentID)
	require.NoError(t, err)
	require.Empty(t, none)
	require.NoError(t, x.s.AcknowledgeResidue(ctx, x.f.AssignmentID, 0, x.admin, "worker-b was powered off", down))
	got, err := x.s.ResidueRecords(ctx, x.f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, x.admin.SubjectID, got[0].AcknowledgedBy)
	require.Equal(t, []string{"worker-b", "worker-b was powered off", down.Probe}, []string{got[0].Worker, got[0].Reason, got[0].Observation})
	require.Nil(t, got[0].ResolvedAt, "an acknowledgement is not a resolution")
	_, err = x.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status='succeeded' WHERE assignment_id=$1 AND generation=0`, x.f.AssignmentID)
	require.NoError(t, err)
	_, err = x.s.ResolveResidues(ctx)
	require.NoError(t, err)
	got, err = x.s.ResidueRecords(ctx, x.f.AssignmentID)
	require.NoError(t, err)
	require.NotNil(t, got[0].ResolvedAt)
}

// needsOperator adds one finished release attempt that the runtime answered needs_operator to, in the shape the
// controller leaves behind: each retry is a new row, and every earlier one gives up the topology as handed_off.
func (x stranded) needsOperator(t *testing.T, generation, retry int, status string) {
	t.Helper()
	key := fmt.Sprintf("op-%s-g%d-r%d", x.f.AssignmentID, generation, retry)
	_, err := x.pool.Exec(t.Context(), `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent_revision,intent,topology,operation_key,status,attempts,error_class,last_error,retry)
 SELECT id,$2,suspend_revision,'suspend',$3,$4,$5,2,'needs_operator','state_conflict',$6 FROM assignments WHERE id=$1`,
		x.f.AssignmentID, generation, x.topology, key, status, retry)
	require.NoError(t, err)
}

func TestReleaseStuckReadsTheGenerationsOwnHistory(t *testing.T) {
	x := strand(t)
	ctx := t.Context()

	summary, stuck, err := x.s.ReleaseStuck(ctx, x.f.AssignmentID, 0)
	require.NoError(t, err)
	require.False(t, stuck, "one release that failed for an ordinary reason is just being retried")
	require.Empty(t, summary)

	// The runtime answers needs_operator three times; the stranded fixture's own failed row is the oldest.
	_, err = x.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status='handed_off',error_class='needs_operator',last_error='state_conflict' WHERE assignment_id=$1 AND generation=0 AND intent='suspend'`, x.f.AssignmentID)
	require.NoError(t, err)
	x.needsOperator(t, 0, 1, "handed_off")
	_, stuck, err = x.s.ReleaseStuck(ctx, x.f.AssignmentID, 0)
	require.NoError(t, err)
	require.False(t, stuck, "two operator answers are not yet a pattern")
	x.needsOperator(t, 0, 2, "failed")
	summary, stuck, err = x.s.ReleaseStuck(ctx, x.f.AssignmentID, 0)
	require.NoError(t, err)
	require.True(t, stuck)
	for _, want := range []string{"suspend", "3", "state_conflict", "needs_operator"} {
		require.Contains(t, summary, want)
	}

	// Another generation's history is not this generation's: the answer is per generation.
	otherSummary, otherStuck, err := x.s.ReleaseStuck(ctx, x.f.AssignmentID, 1)
	require.NoError(t, err)
	require.False(t, otherStuck)
	require.Empty(t, otherSummary)
}

func TestAnAnsweringWorkerWithAStuckReleaseLetsTheResetMoveOn(t *testing.T) {
	x := strand(t)
	ctx := t.Context()
	// The exact situation that blocked a team: the worker is healthy, but its release has been refused again and
	// again because the runtime cannot prove cleanup for a topology it never finished building.
	_, err := x.pool.Exec(ctx, `UPDATE assignment_runtime_operations SET status='handed_off',error_class='needs_operator',last_error='state_conflict' WHERE assignment_id=$1 AND generation=0 AND intent='suspend'`, x.f.AssignmentID)
	require.NoError(t, err)
	x.needsOperator(t, 0, 1, "handed_off")
	x.needsOperator(t, 0, 2, "failed")

	healthy := func(context.Context, string) (string, bool) {
		return "worker answers as a runtime and accepts work", true
	}
	uc := reset.New(x.s, reset.ClockFunc(time.Now), time.Minute).WithResidue(x.s, healthy)
	require.NoError(t, uc.AcknowledgeResidue(ctx, x.admin, x.f.AssignmentID, 0, "旧代从未建成，解封队伍"))

	for i := 0; i < 3; i++ {
		x.advance(t)
	}
	require.Equal(t, 1, x.generation(t), "the reset no longer waits for a generation the runtime cannot release")

	var probe string
	require.NoError(t, x.pool.QueryRow(ctx, `SELECT residue_probe FROM assignment_generations WHERE assignment_id=$1 AND generation=0`, x.f.AssignmentID).Scan(&probe))
	require.Contains(t, probe, "worker answers as a runtime", "the evidence says the worker was healthy")
	require.Contains(t, probe, "state_conflict", "and why the release is stuck")

	var released bool
	require.NoError(t, x.pool.QueryRow(ctx, `SELECT `+"EXISTS(SELECT 1 FROM assignment_runtime_operations o WHERE o.assignment_id=g.assignment_id AND o.generation=g.generation AND o.intent IN ('suspend','destroy','archive') AND o.status='succeeded')"+` FROM assignment_generations g WHERE g.assignment_id=$1 AND g.generation=0`, x.f.AssignmentID).Scan(&released))
	require.False(t, released, "acknowledging is not releasing: the old generation stays unproved")
}

func TestAnAnsweringWorkerWithAnOrdinaryRetryStillKeepsTheResetWaiting(t *testing.T) {
	x := strand(t)
	healthy := func(context.Context, string) (string, bool) {
		return "worker answers as a runtime and accepts work", true
	}
	uc := reset.New(x.s, reset.ClockFunc(time.Now), time.Minute).WithResidue(x.s, healthy)
	err := uc.AcknowledgeResidue(t.Context(), x.admin, x.f.AssignmentID, 0, "不应通过")
	require.ErrorIs(t, err, reset.ErrWorkerAnswering, "a release that is merely failing and being retried is cleaned up normally")
	for i := 0; i < 3; i++ {
		x.advance(t)
	}
	require.Zero(t, x.generation(t))
}

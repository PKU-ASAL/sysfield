package postgres_test

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/placement"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

var requireB = reset.Placement{Mode: reset.PlacementRequire, Worker: "worker-b"}

// cleanAndCutOver drives an admitted request through cleanup to the new generation, the way the existing
// cutover test does: the journal's authoritative completion is simulated by the disposable fixture.
func cleanAndCutOver(t *testing.T, ctx context.Context, pool *pgxpool.Pool, s *postgres.AssignmentRepository, aid, request string) {
	t.Helper()
	advance := func() { require.NoError(t, s.AdvanceRequest(ctx, request, time.Now().Add(time.Minute))) }
	advance()
	_, err := pool.Exec(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent_revision,intent,topology,operation_key,status) SELECT id,generation,suspend_revision,'suspend',topology_name,'cleanup-'||id||'-'||generation,'succeeded' FROM assignments WHERE id=$1`, aid)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET suspend_pending=false WHERE id=$1`, aid)
	require.NoError(t, err)
	advance()
}

func TestAdministratorPlacementIsRecordedAndOnlyAdministratorsMayAskForIt(t *testing.T) {
	pool, f, admin, red, _ := resetFixture(t, "offensive", 3, 0)
	ctx := t.Context()
	s := postgres.NewAssignmentRepository(pool)
	_, err := s.Admit(ctx, f.AssignmentID, "mine", "reason", red, requireB)
	require.ErrorIs(t, err, reset.ErrPlacementForbidden, "a team cannot choose its own worker")
	r, err := s.Admit(ctx, f.AssignmentID, "move", "move to b", admin, requireB)
	require.NoError(t, err)
	require.Equal(t, &requireB, r.Placement)
	same, err := s.Admit(ctx, f.AssignmentID, "move", "move to b", admin, requireB)
	require.NoError(t, err)
	require.Equal(t, r.ID, same.ID, "an exact retry returns the same request")
	_, err = s.Admit(ctx, f.AssignmentID, "move", "move to b", admin, reset.Placement{Mode: reset.PlacementAvoid, Worker: "worker-b"})
	require.ErrorIs(t, err, reset.ErrPayloadChanged, "the same key with a different placement is a different request")
	_, err = s.Admit(ctx, f.AssignmentID, "move", "move to b", admin, reset.Placement{})
	require.ErrorIs(t, err, reset.ErrPayloadChanged)
}

func TestThePlacementRequestTravelsWithTheNewGenerationAndIsReadOnceAtPlacement(t *testing.T) {
	pool, f, admin, _, _ := resetFixture(t, "offensive", 3, 0)
	ctx := t.Context()
	s := postgres.NewAssignmentRepository(pool)
	r, err := s.Admit(ctx, f.AssignmentID, "move", "move to b", admin, requireB)
	require.NoError(t, err)
	var before int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignment_generations WHERE assignment_id=$1 AND placement_mode IS NOT NULL`, f.AssignmentID).Scan(&before))
	require.Zero(t, before, "nothing is recorded on a generation before the new one exists")

	cleanAndCutOver(t, ctx, pool, s, f.AssignmentID, r.ID)
	var mode, worker, topology string
	require.NoError(t, pool.QueryRow(ctx, `SELECT placement_mode,placement_worker,topology FROM assignment_generations WHERE assignment_id=$1 AND generation=1`, f.AssignmentID).Scan(&mode, &worker, &topology))
	require.Equal(t, []string{"require", "worker-b"}, []string{mode, worker})
	var old *string
	require.NoError(t, pool.QueryRow(ctx, `SELECT placement_mode FROM assignment_generations WHERE assignment_id=$1 AND generation=0`, f.AssignmentID).Scan(&old))
	require.Nil(t, old, "the old generation never carries the request")

	var seen placement.Hint
	got, err := postgres.NewRuntimePlacementStore(pool).Place(ctx, f.AssignmentID, topology, func(_ map[string]int, _ string, hint placement.Hint) (string, error) {
		seen = hint
		return "worker-b", nil
	})
	require.NoError(t, err)
	require.Equal(t, "worker-b", got)
	require.Equal(t, placement.Hint{Mode: "require", Worker: "worker-b"}, seen, "Place hands the generation's hint to the chooser")
}

func TestAGenerationWithoutAnAdministratorRequestGetsNoHint(t *testing.T) {
	pool, f, _, red, _ := resetFixture(t, "offensive", 3, 0)
	ctx := t.Context()
	s := postgres.NewAssignmentRepository(pool)
	r, err := s.Admit(ctx, f.AssignmentID, "own", "reason", red, reset.Placement{})
	require.NoError(t, err)
	cleanAndCutOver(t, ctx, pool, s, f.AssignmentID, r.ID)
	var topology string
	require.NoError(t, pool.QueryRow(ctx, `SELECT topology FROM assignment_generations WHERE assignment_id=$1 AND generation=1`, f.AssignmentID).Scan(&topology))
	var seen placement.Hint
	_, err = postgres.NewRuntimePlacementStore(pool).Place(ctx, f.AssignmentID, topology, func(_ map[string]int, _ string, hint placement.Hint) (string, error) {
		seen = hint
		return "worker-a", nil
	})
	require.NoError(t, err)
	require.Equal(t, placement.Hint{}, seen)
}

func TestAnAdministratorMovingAnEnvironmentDoesNotSpendTheTeamsOwnResets(t *testing.T) {
	pool, f, admin, red, _ := resetFixture(t, "offensive", 1, 0)
	ctx := t.Context()
	s := postgres.NewAssignmentRepository(pool)
	r, err := s.Admit(ctx, f.AssignmentID, "move", "move to b", admin, requireB)
	require.NoError(t, err)
	cleanAndCutOver(t, ctx, pool, s, f.AssignmentID, r.ID)
	_, err = pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	require.NoError(t, s.AdvanceRequest(ctx, r.ID, time.Now().Add(time.Minute)))
	done, err := s.Request(ctx, r.ID, admin)
	require.NoError(t, err)
	require.Equal(t, "succeeded", done.Status)
	own, err := s.Admit(ctx, f.AssignmentID, "mine", "my own reset", red, reset.Placement{})
	require.NoError(t, err, "with reset_max=1 the team still has its one reset")
	require.Equal(t, "pending", own.Status)
}

func TestWithoutAPlacementAnAdministratorResetStillCountsAsBefore(t *testing.T) {
	pool, f, admin, red, _ := resetFixture(t, "offensive", 1, 0)
	ctx := t.Context()
	s := postgres.NewAssignmentRepository(pool)
	r, err := s.Admit(ctx, f.AssignmentID, "plain", "plain reset", admin, reset.Placement{})
	require.NoError(t, err)
	cleanAndCutOver(t, ctx, pool, s, f.AssignmentID, r.ID)
	_, err = pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	require.NoError(t, s.AdvanceRequest(ctx, r.ID, time.Now().Add(time.Minute)))
	_, err = s.Admit(ctx, f.AssignmentID, "mine", "my own reset", red, reset.Placement{})
	require.ErrorIs(t, err, reset.ErrPolicy, "the documented behaviour of an administrator reset without a placement is unchanged")
	_ = identity.ErrForbidden
}

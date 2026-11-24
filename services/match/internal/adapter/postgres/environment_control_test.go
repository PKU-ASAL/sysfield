package postgres_test

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/activate"
	ec "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/environmentcontrol"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

func controlRequest(t *testing.T, s *postgres.AssignmentRepository, id, op string) ec.Request {
	t.Helper()
	a, err := s.GetAssignment(t.Context(), id)
	require.NoError(t, err)
	return ec.Request{AssignmentID: id, Operation: op, Key: randomID(t, "control"), Reason: "test operation", Generation: a.Assignment.Generation, Version: a.Version}
}
func TestAdminPauseResumeAndArchivePreserveScope(t *testing.T) {
	pool, f, admin, red, blue := resetFixture(t, "adversarial", 2, 0)
	s := postgres.NewAssignmentRepository(pool)
	ctx := t.Context()
	// Existing scoring inclusion must remain unchanged; canonical evidence is
	// independently covered below with nonempty real files and DB references.
	_, err := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	var scoreIncluded bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT score_included FROM assignments WHERE id=$1`, f.AssignmentID).Scan(&scoreIncluded))
	in := controlRequest(t, s, f.AssignmentID, "pause")
	for _, p := range []identity.Principal{red, blue} {
		_, err = s.ControlEnvironment(ctx, in, p)
		require.ErrorIs(t, err, identity.ErrForbidden)
	}
	_, err = s.ControlEnvironment(ctx, in, admin)
	require.NoError(t, err)
	_, err = s.ControlEnvironment(ctx, in, admin)
	require.NoError(t, err, "same request replay")
	changed := in
	changed.Reason = "different"
	_, err = s.ControlEnvironment(ctx, changed, admin)
	require.Error(t, err)
	a, err := s.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.True(t, a.Assignment.AdminPaused)
	require.True(t, a.Assignment.SuspendPending)
	require.False(t, a.Assignment.Active)
	_, err = s.ActivateAssignment(ctx, f.CampaignID, f.TeamID, f.AssignmentID)
	require.ErrorIs(t, err, activate.ErrUnavailable)
	_, err = s.Admit(ctx, f.AssignmentID, "reset-paused", "must fail", admin, reset.Placement{})
	require.Error(t, err)
	_, err = s.ControlEnvironment(ctx, controlRequest(t, s, f.AssignmentID, "resume"), admin)
	require.Error(t, err, "teardown barrier")
	// Unit fixture simulates durable executor completion, never production cleanup.
	ok, err := s.CompleteSuspend(ctx, f.AssignmentID, a.Version)
	require.NoError(t, err)
	require.True(t, ok)
	_, err = s.ControlEnvironment(ctx, controlRequest(t, s, f.AssignmentID, "resume"), admin)
	require.NoError(t, err)
	a, err = s.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.False(t, a.Assignment.AdminPaused)
	require.True(t, a.Assignment.Active)
	require.Equal(t, 0, a.Assignment.Generation)
	require.Nil(t, a.Assignment.Outcome)
	_, err = s.ControlEnvironment(ctx, controlRequest(t, s, f.AssignmentID, "archive"), admin)
	require.NoError(t, err)
	a, err = s.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.True(t, a.Assignment.AdminArchived)
	require.True(t, a.Assignment.Retired)
	require.False(t, a.Assignment.Active)
	require.Equal(t, "pending", a.Assignment.CleanupState)
	_, err = s.ControlEnvironment(ctx, controlRequest(t, s, f.AssignmentID, "resume"), admin)
	require.Error(t, err)
	_, err = s.ActivateAssignment(ctx, f.CampaignID, f.TeamID, f.AssignmentID)
	require.Error(t, err)
	var retained bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT score_included FROM assignments WHERE id=$1`, f.AssignmentID).Scan(&retained))
	require.Equal(t, scoreIncluded, retained)
	var scenarioActive bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT retired_at IS NULL FROM campaign_scenarios WHERE campaign_id=$1 AND revision_id=$2`, f.CampaignID, f.RevisionID).Scan(&scenarioActive))
	require.True(t, scenarioActive)
	var n int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignment_admin_operations WHERE assignment_id=$1`, f.AssignmentID).Scan(&n))
	require.Equal(t, 3, n)
	events, err := s.ListEvents(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Len(t, events, 3)
}
func TestAdminControlsFenceResetStaleVersionAndDemotedAdmin(t *testing.T) {
	pool, f, admin, red, _ := resetFixture(t, "offensive", 2, 0)
	s := postgres.NewAssignmentRepository(pool)
	ctx := t.Context()
	stale := controlRequest(t, s, f.AssignmentID, "archive")
	stale.Version++
	_, err := s.ControlEnvironment(ctx, stale, admin)
	require.Error(t, err)
	_, err = s.Admit(ctx, f.AssignmentID, "reset", "reason", red, reset.Placement{})
	require.NoError(t, err)
	_, err = s.ControlEnvironment(ctx, controlRequest(t, s, f.AssignmentID, "archive"), admin)
	require.Error(t, err)
	_, err = pool.Exec(ctx, `UPDATE users SET role='contestant' WHERE id=$1`, admin.SubjectID)
	require.NoError(t, err)
	_, err = s.ControlEnvironment(ctx, controlRequest(t, s, f.AssignmentID, "pause"), admin)
	require.ErrorIs(t, err, identity.ErrForbidden)
}
func TestAdminPauseActivationRaceCannotUnlock(t *testing.T) {
	_, f, admin, _, _ := resetFixture(t, "offensive", 2, 0)
	pool := testPool(t)
	s := postgres.NewAssignmentRepository(pool)
	ctx := t.Context()
	in := controlRequest(t, s, f.AssignmentID, "pause")
	var wg sync.WaitGroup
	wg.Add(2)
	errs := make(chan error, 2)
	go func() { defer wg.Done(); _, e := s.ControlEnvironment(ctx, in, admin); errs <- e }()
	go func() {
		defer wg.Done()
		_, e := s.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, f.AssignmentID, time.Now().Add(time.Minute))
		if e != nil && e != activate.ErrUnavailable {
			errs <- e
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	a, err := s.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.True(t, a.Assignment.AdminPaused)
	require.False(t, a.Assignment.Active)
}
func TestAdminResumeNeverStopsAnotherEnvironment(t *testing.T) {
	pool, f, admin, _, _ := resetFixture(t, "offensive", 2, 0)
	s := postgres.NewAssignmentRepository(pool)
	ctx := t.Context()
	_, err := s.ControlEnvironment(ctx, controlRequest(t, s, f.AssignmentID, "pause"), admin)
	require.NoError(t, err)
	a, err := s.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	_, err = s.CompleteSuspend(ctx, f.AssignmentID, a.Version)
	require.NoError(t, err)
	second := randomID(t, "asg")
	_, err = pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at,active) VALUES($1,$2,$3,$4,$5,'digest',now(),true)`, second, f.CampaignID, f.TeamID, f.RevisionID, randomID(t, "cf"))
	require.NoError(t, err)
	seedMatch(t, ctx, pool, second, f.CampaignID, f.TeamID)
	other, err := s.GetAssignment(ctx, second)
	require.NoError(t, err)
	_, err = s.ControlEnvironment(ctx, controlRequest(t, s, f.AssignmentID, "resume"), admin)
	require.Error(t, err)
	_, err = s.ControlEnvironment(ctx, controlRequest(t, s, f.AssignmentID, "archive"), admin)
	require.NoError(t, err)
	after, err := s.GetAssignment(ctx, second)
	require.NoError(t, err)
	require.Equal(t, other, after)
}

// Canonical evidence is fixture-written through the production writer, not a
// live sensor. Admin controls must neither remove references nor alter bytes.
func TestAdminControlsPreserveCanonicalEvidence(t *testing.T) {
	pool, f, admin, _, _ := resetFixture(t, "offensive", 2, 0)
	s := postgres.NewAssignmentRepository(pool)
	ctx := t.Context()
	topology, err := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 0)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET topology_name=$1 WHERE id=$2`, topology, f.AssignmentID)
	require.NoError(t, err)
	_, err = s.RegisterObservation(ctx, topology)
	require.NoError(t, err)
	before, err := s.ListObservations(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.NotEmpty(t, before)
	root := t.TempDir()
	writer := observationarchive.NewWriter(root, 1<<20, 1)
	require.NoError(t, writer.Append(topology, `{"type":"admin-control-fixture","process_exec":{"process":{"binary":"/bin/true"}}}`))
	_, err = writer.Seal(topology, 1)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	snapshot := func() map[string]string {
		files := map[string]string{}
		require.NoError(t, filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			files[path] = string(data)
			return nil
		}))
		return files
	}
	bytesBefore := snapshot()
	require.NotEmpty(t, bytesBefore)
	for _, operation := range []string{"pause", "archive"} {
		_, err = s.ControlEnvironment(ctx, controlRequest(t, s, f.AssignmentID, operation), admin)
		require.NoError(t, err)
		after, err := s.ListObservations(ctx, f.AssignmentID)
		require.NoError(t, err)
		require.Equal(t, before, after)
		require.Equal(t, bytesBefore, snapshot())
	}
}

func TestAdminPauseBeforeOpenAndClosedArchive(t *testing.T) {
	pool, f, admin, _, _ := resetFixture(t, "offensive", 2, 0)
	s := postgres.NewAssignmentRepository(pool)
	ctx := t.Context()
	_, err := pool.Exec(ctx, `UPDATE campaigns SET state='committed' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	_, err = s.ControlEnvironment(ctx, controlRequest(t, s, f.AssignmentID, "pause"), admin)
	require.NoError(t, err)
	records, err := s.LoadActive(ctx)
	require.NoError(t, err)
	found := false
	for _, record := range records {
		if record.Assignment.ID == f.AssignmentID {
			found = true
			require.True(t, record.Assignment.AdminPaused)
		}
	}
	require.True(t, found, "committed pauses must still be reconciled")
	_, err = s.ControlEnvironment(ctx, controlRequest(t, s, f.AssignmentID, "resume"), admin)
	require.Error(t, err, "not open")
	_, err = pool.Exec(ctx, `UPDATE campaigns SET state='closed' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	_, err = s.ControlEnvironment(ctx, controlRequest(t, s, f.AssignmentID, "archive"), admin)
	require.NoError(t, err)
}

func TestAdminResumePreservesRunningResetReservation(t *testing.T) {
	pool, f, admin, red, _ := resetFixture(t, "offensive", 2, 0)
	s := postgres.NewAssignmentRepository(pool)
	ctx := t.Context()
	second := randomID(t, "asg")
	_, err := pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at,active,admin_paused) VALUES($1,$2,$3,$4,$5,'digest',now(),false,true)`, second, f.CampaignID, f.TeamID, f.RevisionID, randomID(t, "cf"))
	require.NoError(t, err)
	seedMatch(t, ctx, pool, second, f.CampaignID, f.TeamID)
	request, err := s.Admit(ctx, f.AssignmentID, "reserved-slot", "test reset", red, reset.Placement{})
	require.NoError(t, err)
	require.NoError(t, s.AdvanceRequest(ctx, request.ID, time.Now().Add(time.Minute)))
	resetting, err := s.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.False(t, resetting.Assignment.Active)
	before, err := s.GetAssignment(ctx, second)
	require.NoError(t, err)
	_, err = s.ControlEnvironment(ctx, controlRequest(t, s, second, "resume"), admin)
	require.Error(t, err, "running reset retains the team's slot while inactive")
	after, err := s.GetAssignment(ctx, second)
	require.NoError(t, err)
	require.Equal(t, before, after)
	events, err := s.ListEvents(ctx, second)
	require.NoError(t, err)
	require.Empty(t, events, "rejected admission must not append events")
	_, err = pool.Exec(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent_revision,intent,topology,operation_key,status) SELECT id,generation,suspend_revision,'suspend',topology_name,'cleanup-'||id,'succeeded' FROM assignments WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET suspend_pending=false WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	require.NoError(t, s.AdvanceRequest(ctx, request.ID, time.Now().Add(time.Minute)))
	var active int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE campaign_id=$1 AND active`, f.CampaignID).Scan(&active))
	require.Equal(t, 1, active)
}

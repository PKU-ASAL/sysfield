package postgres_test

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/activate"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reset"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func resetFixture(t *testing.T, mode string, max, cool int) (*pgxpool.Pool, fixture, identity.Principal, identity.Principal, identity.Principal) {
	t.Helper()
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "draft", time.Now().Add(time.Hour), true)
	_, err := pool.Exec(ctx, `UPDATE campaigns SET mode=$2,reset_max=$3,reset_cooldown_seconds=$4 WHERE id=$1`, f.CampaignID, mode, max, cool)
	require.NoError(t, err)
	blue := randomID(t, "blue")
	_, err = pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,'blue')`, f.CampaignID, blue)
	require.NoError(t, err)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	mid := campaign.DeriveOffensiveMatchID(f.CampaignID, f.TeamID)
	if mode == "adversarial" {
		mid = campaign.DeriveAdversarialMatchID(f.CampaignID, f.TeamID, blue)
	}
	_, err = tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,red_team_id,blue_team_id) VALUES($1,$2,$3,NULLIF($4,''))`, mid, f.CampaignID, f.TeamID, map[bool]string{true: blue}[mode == "adversarial"])
	require.NoError(t, err)
	seats := []struct{ team, role string }{{f.TeamID, "red"}}
	if mode == "adversarial" {
		seats = append(seats, struct{ team, role string }{blue, "blue"})
	}
	for _, s := range seats {
		_, err = tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,$5)`, mid+s.role, mid, f.CampaignID, s.team, s.role)
		require.NoError(t, err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO match_environments(match_id,campaign_id,assignment_id,scenario_revision_id,ordinal) VALUES($1,$2,$3,$4,0)`, mid, f.CampaignID, f.AssignmentID, f.RevisionID)
	require.NoError(t, err)
	if mode == "offensive" {
		_, err = tx.Exec(ctx, `INSERT INTO match_observers(match_id,campaign_id,team_id) VALUES($1,$2,$3)`, mid, f.CampaignID, blue)
		require.NoError(t, err)
	}
	require.NoError(t, tx.Commit(ctx))
	_, err = pool.Exec(ctx, `UPDATE campaigns SET state='open',window_open_at=now()-interval '1 minute' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	var admin string
	require.NoError(t, pool.QueryRow(ctx, `INSERT INTO users(name,role) VALUES('reset admin','admin') RETURNING id`).Scan(&admin))
	return pool, f, identity.Principal{Kind: identity.User, SubjectID: admin, Role: "admin"}, identity.Principal{Kind: identity.Team, SubjectID: f.TeamID, CampaignID: f.CampaignID, TeamID: f.TeamID}, identity.Principal{Kind: identity.Team, SubjectID: blue, CampaignID: f.CampaignID, TeamID: blue}
}
func TestResetApprovalIdempotencyAndAuthorization(t *testing.T) {
	pool, f, admin, red, blue := resetFixture(t, "adversarial", 2, 60)
	s := postgres.NewAssignmentRepository(pool)
	ctx := t.Context()
	r, err := s.Admit(ctx, f.AssignmentID, "key", "broken service", blue, reset.Placement{})
	require.NoError(t, err)
	require.Equal(t, "awaiting_approval", r.Status)
	again, err := s.Admit(ctx, f.AssignmentID, "key", "broken service", blue, reset.Placement{})
	require.NoError(t, err)
	require.Equal(t, r.ID, again.ID)
	_, err = s.Admit(ctx, f.AssignmentID, "key", "changed body", blue, reset.Placement{})
	require.ErrorIs(t, err, reset.ErrConflict)
	_, err = s.Admit(ctx, f.AssignmentID, "another", "also broken", red, reset.Placement{})
	require.ErrorIs(t, err, reset.ErrConflict)
	_, err = s.Decision(ctx, r.ID, red, true)
	require.ErrorIs(t, err, identity.ErrForbidden)
	approved, err := s.Decision(ctx, r.ID, admin, true)
	require.NoError(t, err)
	require.Equal(t, "pending", approved.Status)
	_, err = s.Decision(ctx, r.ID, admin, true)
	require.NoError(t, err)
	foreign := red
	foreign.TeamID = "other"
	_, err = s.Request(ctx, r.ID, foreign)
	require.ErrorIs(t, err, identity.ErrForbidden)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET reset_max=3 WHERE id=$1`, f.CampaignID)
	require.Error(t, err)
}
func TestResetRejectDoesNotChangeEnvironment(t *testing.T) {
	pool, f, admin, red, _ := resetFixture(t, "adversarial", 2, 0)
	s := postgres.NewAssignmentRepository(pool)
	r, err := s.Admit(t.Context(), f.AssignmentID, "request", "reason", red, reset.Placement{})
	require.NoError(t, err)
	r, err = s.Decision(t.Context(), r.ID, admin, false)
	require.NoError(t, err)
	require.Equal(t, "rejected", r.Status)
	a, err := s.GetAssignment(t.Context(), f.AssignmentID)
	require.NoError(t, err)
	require.Zero(t, a.Assignment.Generation)
	require.True(t, a.Assignment.Active)
	_, err = s.Decision(t.Context(), r.ID, admin, true)
	require.ErrorIs(t, err, reset.ErrConflict)
}
func TestResetResumesCleanupCutoverAndReadyWithoutDoubleGeneration(t *testing.T) {
	pool, f, admin, red, _ := resetFixture(t, "offensive", 1, 60)
	ctx := t.Context()
	s := postgres.NewAssignmentRepository(pool)
	r, err := s.Admit(ctx, f.AssignmentID, "key", "reason", red, reset.Placement{})
	require.NoError(t, err)
	require.NoError(t, s.AdvanceRequest(ctx, r.ID, time.Now().Add(time.Minute)))
	a, err := s.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.False(t, a.Assignment.Active)
	require.Zero(t, a.Assignment.Generation)
	// Re-create repository as after a process restart. Unconfirmed cleanup cannot cut over.
	s = postgres.NewAssignmentRepository(pool)
	require.NoError(t, s.AdvanceRequest(ctx, r.ID, time.Now().Add(time.Minute)))
	a, err = s.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Zero(t, a.Assignment.Generation)
	// Disposable fixture simulates the existing journal's authoritative completion.
	_, err = pool.Exec(ctx, `INSERT INTO assignment_runtime_operations(assignment_id,generation,intent_revision,intent,topology,operation_key,status) SELECT id,generation,suspend_revision,'suspend',topology_name,'cleanup-'||id,'succeeded' FROM assignments WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET suspend_pending=false WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	require.NoError(t, s.AdvanceRequest(ctx, r.ID, time.Now().Add(time.Minute)))
	r, err = s.Request(ctx, r.ID, red)
	require.NoError(t, err)
	require.Equal(t, "rebuilding", r.Status)
	require.Equal(t, 1, *r.NewGeneration)
	s = postgres.NewAssignmentRepository(pool)
	require.NoError(t, s.AdvanceRequest(ctx, r.ID, time.Now().Add(time.Minute)))
	a, err = s.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, 1, a.Assignment.Generation)
	_, err = pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	require.NoError(t, s.AdvanceRequest(ctx, r.ID, time.Now().Add(time.Minute)))
	r, err = s.Request(ctx, r.ID, admin)
	require.NoError(t, err)
	require.Equal(t, "succeeded", r.Status)
	// Exact retry still returns original result even though quota/cooldown is now exhausted.
	again, err := s.Admit(ctx, f.AssignmentID, "key", "reason", red, reset.Placement{})
	require.NoError(t, err)
	require.Equal(t, r.ID, again.ID)
	_, err = s.Admit(ctx, f.AssignmentID, "new", "reason", red, reset.Placement{})
	require.ErrorIs(t, err, reset.ErrPolicy)
	generations, err := s.List(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.NotEmpty(t, generations)
}
func TestOffensiveResetDisabledByDefaultAndBlueCannotMutate(t *testing.T) {
	pool, f, _, red, blue := resetFixture(t, "offensive", 0, 0)
	s := postgres.NewAssignmentRepository(pool)
	_, err := s.Admit(t.Context(), f.AssignmentID, "red", "reason", red, reset.Placement{})
	require.ErrorIs(t, err, reset.ErrPolicy)
	_, err = s.Admit(t.Context(), f.AssignmentID, "blue", "reason", blue, reset.Placement{})
	require.ErrorIs(t, err, identity.ErrForbidden)
}

func TestResetConcurrentRequestDeduplicationAndCooling(t *testing.T) {
	pool, f, _, red, _ := resetFixture(t, "offensive", 5, 3600)
	ctx := t.Context()
	s := postgres.NewAssignmentRepository(pool)
	type result struct {
		r reset.Request
		e error
	}
	results := make(chan result, 8)
	for range 8 {
		go func() {
			r, e := s.Admit(ctx, f.AssignmentID, "same", "reason", red, reset.Placement{})
			results <- result{r, e}
		}()
	}
	id := ""
	for range 8 {
		got := <-results
		require.NoError(t, got.e)
		if id == "" {
			id = got.r.ID
		}
		require.Equal(t, id, got.r.ID)
	}
	require.NoError(t, s.AdvanceRequest(ctx, id, time.Now().Add(time.Minute)))
	// Simulated terminal failure keeps its started attempt in policy accounting.
	_, e := pool.Exec(ctx, `UPDATE reset_requests SET status='failed' WHERE id=$1`, id)
	require.NoError(t, e)
	_, e = pool.Exec(ctx, `UPDATE assignments SET active=true WHERE id=$1`, f.AssignmentID)
	require.NoError(t, e)
	_, e = s.Admit(ctx, f.AssignmentID, "next", "reason", red, reset.Placement{})
	require.ErrorIs(t, e, reset.ErrPolicy, "cooldown independent of remaining quota")
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM reset_requests WHERE assignment_id=$1`, f.AssignmentID).Scan(&count))
	require.Equal(t, 1, count)
}

func TestFailedResetAttemptMovesBehindUnattemptedRequest(t *testing.T) {
	pool, f, _, red, _ := resetFixture(t, "offensive", 5, 0)
	s := postgres.NewAssignmentRepository(pool)
	ctx := t.Context()
	first, e := s.Admit(ctx, f.AssignmentID, "first", "reason", red, reset.Placement{})
	require.NoError(t, e)
	// A second assignment in the same fixture has its own request history.
	secondID := randomID(t, "fairness")
	secondRevision := randomID(t, "rev")
	_, e = pool.Exec(ctx, `INSERT INTO scenarios(revision_id,digest,bundle_ref,published_at) VALUES($1,'digest','bundle',now())`, secondRevision)
	require.NoError(t, e)
	_, e = pool.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,'second',1)`, f.CampaignID, secondRevision)
	require.NoError(t, e)
	_, e = pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at) SELECT $2,campaign_id,team_id,$3,$2,'',ready_deadline_at FROM assignments WHERE id=$1`, f.AssignmentID, secondID, secondRevision)
	require.NoError(t, e)
	seedMatch(t, ctx, pool, secondID, f.CampaignID, f.TeamID)
	second, e := s.Admit(ctx, secondID, "second", "reason", red, reset.Placement{})
	require.NoError(t, e)
	require.NoError(t, s.AttemptRequest(ctx, first.ID))
	due, e := s.DueRequests(ctx)
	require.NoError(t, e)
	positions := map[string]int{}
	for i, r := range due {
		positions[r.ID] = i
	}
	require.Less(t, positions[second.ID], positions[first.ID])
}

func TestAwaitingResetExpiresWhenCampaignCloses(t *testing.T) {
	pool, f, _, red, _ := resetFixture(t, "adversarial", 2, 0)
	s := postgres.NewAssignmentRepository(pool)
	ctx := t.Context()
	r, e := s.Admit(ctx, f.AssignmentID, "expire", "reason", red, reset.Placement{})
	require.NoError(t, e)
	_, e = pool.Exec(ctx, `UPDATE campaigns SET state='closed' WHERE id=$1`, f.CampaignID)
	require.NoError(t, e)
	require.NoError(t, s.AdvanceRequest(ctx, r.ID, time.Now().Add(time.Minute)))
	r, e = s.Request(ctx, r.ID, red)
	require.NoError(t, e)
	require.Equal(t, "failed", r.Status)
	a, e := s.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, e)
	require.Zero(t, a.Assignment.Generation)
}

func TestResetRejectionsHaveSpecificReasons(t *testing.T) {
	for _, tc := range []struct {
		name, code, state, busy, window        string
		max, cool                              int
		inactive, started, suspending, removed bool
	}{
		{name: "disabled", code: "reset_disabled", max: 0},
		{name: "quota", code: "reset_quota_exhausted", max: 1, started: true},
		{name: "cooldown", code: "reset_cooldown", max: 2, cool: 3600, started: true},
		{name: "not started", code: "reset_not_started", max: 2, state: "committed"},
		{name: "ended", code: "reset_closed", max: 2, state: "closed"},
		{name: "inactive", code: "reset_inactive", max: 2, inactive: true},
		{name: "closed inactive", code: "reset_closed", max: 2, state: "closed", inactive: true},
		{name: "future window", code: "reset_not_started", max: 2, window: "future"},
		{name: "past window", code: "reset_closed", max: 2, window: "past"},
		{name: "suspending", code: "reset_suspending", max: 2, inactive: true, suspending: true},
		{name: "removed", code: "reset_removed", max: 2, inactive: true, removed: true},
		{name: "approval", code: "reset_awaiting_approval", max: 2, busy: "awaiting_approval"},
		{name: "pending", code: "reset_pending", max: 2, busy: "pending"},
		{name: "running", code: "reset_running", max: 2, busy: "running", inactive: true},
		{name: "rebuilding", code: "reset_running", max: 2, busy: "rebuilding", inactive: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pool, f, admin, red, _ := resetFixture(t, "offensive", tc.max, tc.cool)
			ctx := t.Context()
			s := postgres.NewAssignmentRepository(pool)
			if tc.started || tc.busy != "" {
				r, err := s.Admit(ctx, f.AssignmentID, "old", "previous", admin, reset.Placement{})
				require.NoError(t, err)
				if tc.started {
					_, err = pool.Exec(ctx, `UPDATE reset_requests SET status='failed',started_at=clock_timestamp() WHERE id=$1`, r.ID)
				} else {
					_, err = pool.Exec(ctx, `UPDATE reset_requests SET status=$2 WHERE id=$1`, r.ID, tc.busy)
				}
				require.NoError(t, err)
			}
			if tc.state != "" {
				_, err := pool.Exec(ctx, `UPDATE campaigns SET state=$2 WHERE id=$1`, f.CampaignID, tc.state)
				require.NoError(t, err)
			}
			if tc.inactive {
				_, err := pool.Exec(ctx, `UPDATE assignments SET active=false WHERE id=$1`, f.AssignmentID)
				require.NoError(t, err)
			}
			if tc.suspending {
				_, err := pool.Exec(ctx, `UPDATE assignments SET suspend_pending=true WHERE id=$1`, f.AssignmentID)
				require.NoError(t, err)
			}
			actor := red
			if tc.removed {
				_, err := pool.Exec(ctx, `UPDATE assignments SET retired_at=now() WHERE id=$1`, f.AssignmentID)
				require.NoError(t, err)
				actor = admin
			}
			if tc.window == "future" {
				_, err := pool.Exec(ctx, `UPDATE campaigns SET window_open_at=now()+interval '10 minutes',window_close_at=now()+interval '1 hour' WHERE id=$1`, f.CampaignID)
				require.NoError(t, err)
			}
			if tc.window == "past" {
				_, err := pool.Exec(ctx, `UPDATE campaigns SET window_open_at=now()-interval '1 hour',window_close_at=now()-interval '10 minutes' WHERE id=$1`, f.CampaignID)
				require.NoError(t, err)
			}
			_, err := s.Admit(ctx, f.AssignmentID, "new", "new reason", actor, reset.Placement{})
			require.Error(t, err)
			var rejection *reset.Rejection
			require.ErrorAs(t, err, &rejection)
			require.Equal(t, tc.code, rejection.Code())
			var count int
			require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM reset_requests WHERE assignment_id=$1 AND idempotency_key='new'`, f.AssignmentID).Scan(&count))
			require.Zero(t, count)
		})
	}
}

func TestResetRejectsWhileAssignmentIsSuspending(t *testing.T) {
	pool, f, _, red, _ := resetFixture(t, "offensive", 1, 0)
	ctx := t.Context()
	s := postgres.NewAssignmentRepository(pool)
	// A switch-back can make the assignment active again before its previous
	// teardown is confirmed. Reset must report that window instead of creating
	// a request that can never pass the suspend barrier.
	_, err := pool.Exec(ctx, `UPDATE assignments SET active=true,suspend_pending=true WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = s.Admit(ctx, f.AssignmentID, "suspending", "wait for cleanup", red, reset.Placement{})
	require.ErrorIs(t, err, reset.ErrSuspending)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM reset_requests WHERE assignment_id=$1`, f.AssignmentID).Scan(&count))
	require.Zero(t, count)
}

func TestAbandonQuarantinesOldGenerationAndUnblocksOtherAssignments(t *testing.T) {
	pool, f, admin, red, _ := resetFixture(t, "offensive", 1, 0)
	ctx := t.Context()
	s := postgres.NewAssignmentRepository(pool)

	// A second assignment in the same Match/team lets us prove the blocking
	// scope moved from team-wide to the target assignment.
	secondRevision := randomID(t, "rev")
	_, err := pool.Exec(ctx, `INSERT INTO scenarios(revision_id,digest,bundle_ref,published_at) VALUES($1,'digest','bundle',now())`, secondRevision)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO campaign_scenarios(campaign_id,revision_id,display_name,ordinal) VALUES($1,$2,'second',1)`, f.CampaignID, secondRevision)
	require.NoError(t, err)
	second := randomID(t, "asg")
	_, err = pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at,active)
		VALUES($1,$2,$3,$4,$5,'digest',now()+interval '1 hour',false)`, second, f.CampaignID, f.TeamID, secondRevision, randomID(t, "cf"))
	require.NoError(t, err)
	matchID := campaign.DeriveOffensiveMatchID(f.CampaignID, f.TeamID)
	_, err = pool.Exec(ctx, `INSERT INTO match_environments(match_id,campaign_id,assignment_id,scenario_revision_id,ordinal)
		VALUES($1,$2,$3,$4,1)`, matchID, f.CampaignID, second, secondRevision)
	require.NoError(t, err)

	r, err := s.Admit(ctx, f.AssignmentID, "stuck", "cleanup cannot finish", red, reset.Placement{})
	require.NoError(t, err)
	require.NoError(t, s.AdvanceRequest(ctx, r.ID, time.Now().Add(time.Minute)))
	r, err = s.Request(ctx, r.ID, admin)
	require.NoError(t, err)
	require.Equal(t, "running", r.Status)

	abandoned, err := s.Abandon(ctx, r.ID, admin, "operator stops waiting; old topology is stranded")
	require.NoError(t, err)
	require.Equal(t, "abandoned", abandoned.Status)
	require.Equal(t, admin.SubjectID, abandoned.AbandonedBy)
	require.NotEmpty(t, abandoned.AbandonReason)
	var quarantined *time.Time
	require.NoError(t, pool.QueryRow(ctx, `SELECT quarantined_at FROM assignment_generations
		WHERE assignment_id=$1 AND generation=(SELECT generation FROM assignments WHERE id=$1)`, f.AssignmentID).Scan(&quarantined))
	require.NotNil(t, quarantined)
	first, err := s.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.True(t, first.Assignment.SuspendPending, "abandon must not fake release")
	require.False(t, first.Assignment.Active)

	// The quarantined target cannot be activated or reset, but the team's other
	// assignment is no longer blocked by its abandoned request.
	_, err = s.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, f.AssignmentID, time.Now().Add(time.Hour))
	require.ErrorIs(t, err, activate.ErrQuarantined)
	_, err = s.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, second, time.Now().Add(time.Hour))
	require.NoError(t, err)
}

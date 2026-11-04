package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/activate"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/migrations"
	"github.com/stretchr/testify/require"
)

func TestActivationRearmsReadyInSameGeneration(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Minute))
	store := postgres.NewAssignmentRepository(pool)
	slot, err := store.ReserveSubnet(ctx, f.AssignmentID, 0)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	second := randomID(t, "asg")
	_, err = pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at,active) VALUES($1,$2,$3,$4,$5,'digest',now(),false)`, second, f.CampaignID, f.TeamID, f.RevisionID, randomID(t, "cf"))
	require.NoError(t, err)
	seedMatch(t, ctx, pool, second, f.CampaignID, f.TeamID)
	_, err = store.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, second, time.Now().Add(time.Minute))
	require.NoError(t, err)
	deadline := time.Now().Add(20 * time.Minute)
	_, err = store.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, f.AssignmentID, deadline)
	require.NoError(t, err)
	row, err := store.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Nil(t, row.Assignment.Outcome, "ready outcome from previous run must not block recreation")
	require.Equal(t, 0, row.Assignment.Generation)
	records, err := store.LoadActive(ctx)
	require.NoError(t, err)
	require.True(t, findRecord(t, records, f.AssignmentID).SuspendPending, "rapid reactivation retains unfinished teardown")
	_, err = store.ReserveSubnet(ctx, f.AssignmentID, 0)
	require.Error(t, err, "pending suspension must prevent reuse until confirmed")
	done, err := store.CompleteSuspend(ctx, f.AssignmentID, row.Version)
	require.NoError(t, err)
	require.True(t, done)
	after, err := store.ReserveSubnet(ctx, f.AssignmentID, 0)
	require.NoError(t, err)
	require.Equal(t, slot, after)
	_, err = store.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, f.AssignmentID, deadline.Add(time.Hour))
	require.NoError(t, err)
	row, err = store.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.WithinDuration(t, deadline, row.Assignment.ReadyDeadlineAt, time.Millisecond)
}

func TestActivationHonorsTwoParallelRedSlots(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE campaigns SET max_active_per_team=2 WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	ids := []string{f.AssignmentID}
	for range 2 {
		id := randomID(t, "asg")
		_, err = pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at,active) VALUES($1,$2,$3,$4,$5,'digest',now()+interval '1 hour',false)`, id, f.CampaignID, f.TeamID, f.RevisionID, randomID(t, "cf"))
		require.NoError(t, err)
		seedMatch(t, ctx, pool, id, f.CampaignID, f.TeamID)
		ids = append(ids, id)
	}
	repo := postgres.NewAssignmentRepository(pool)
	suspended, err := repo.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, ids[1], time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.Empty(t, suspended)
	var activeCount int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE id=ANY($1) AND active`, ids).Scan(&activeCount))
	require.Equal(t, 2, activeCount)
	suspended, err = repo.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, ids[2], time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.Len(t, suspended, 1)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE id=ANY($1) AND active`, ids).Scan(&activeCount))
	require.Equal(t, 2, activeCount)
}

func TestActivationPersistsRevocationAndInvalidatesPackage(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Minute))
	second := randomID(t, "asg")
	_, err := pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at,active) VALUES($1,$2,$3,$4,$5,'digest',now(),false)`, second, f.CampaignID, f.TeamID, f.RevisionID, randomID(t, "cf"))
	require.NoError(t, err)
	seedMatch(t, ctx, pool, second, f.CampaignID, f.TeamID)
	_, err = pool.Exec(ctx, `INSERT INTO access_leases(assignment_id,peer_id,granted_at,expires_at,tunnel_ip,generation,destination_cidrs) VALUES($1,$2,now(),now()+interval '1 hour','100.64.0.254',0,ARRAY['10.204.1.0/24'])`, f.AssignmentID, randomID(t, "peer"))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE access_leases SET revoked_at=now(),deregistered_at=now() WHERE assignment_id=$1`, f.AssignmentID)
	})
	_, err = pool.Exec(ctx, `INSERT INTO provisioned_packages(assignment_id,assignment_version,encrypted_payload,expires_at) VALUES($1,0,'ciphertext',now()+interval '1 hour')`, f.AssignmentID)
	require.NoError(t, err)
	_, err = postgres.NewAssignmentRepository(pool).ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, second, time.Now().Add(time.Minute))
	require.NoError(t, err)
	var revoked, released bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT revoked_at IS NOT NULL,deregistered_at IS NOT NULL FROM access_leases WHERE assignment_id=$1`, f.AssignmentID).Scan(&revoked, &released))
	require.True(t, revoked, "switch transaction must durably queue peer removal")
	require.False(t, released, "only confirmed data-plane deletion may release address")
	var packages int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM provisioned_packages WHERE assignment_id=$1`, f.AssignmentID).Scan(&packages))
	require.Zero(t, packages)
}

func TestActivationRejectsUnavailableCampaignAndDestroyedAssignment(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAssignmentRepository(pool)
	for _, tc := range []struct {
		state campaign.State
		want  error
	}{
		{campaign.StateDraft, activate.ErrNotStarted},
		{campaign.StateCommitted, activate.ErrNotStarted},
		{campaign.StateClosed, activate.ErrClosed},
		{campaign.StateArchived, activate.ErrArchived},
	} {
		f := seedFixture(t, ctx, pool, tc.state, time.Now().Add(time.Minute))
		_, err := store.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, f.AssignmentID, time.Now().Add(time.Minute))
		require.ErrorIs(t, err, tc.want)
	}
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Minute))
	_, err := pool.Exec(ctx, `UPDATE assignments SET active=false,outcome='destroyed' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = store.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, f.AssignmentID, time.Now().Add(time.Minute))
	require.ErrorIs(t, err, activate.ErrDestroyed)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET window_open_at=now()-interval '2 hours',window_close_at=now()-interval '1 hour' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	_, err = store.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, f.AssignmentID, time.Now().Add(time.Minute))
	require.ErrorIs(t, err, activate.ErrExpired)
}

func TestActivationReportsPausedAndRetiredAtTransactionBoundary(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	store := postgres.NewAssignmentRepository(pool)
	for _, retired := range []bool{false, true} {
		f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Minute))
		_, err := pool.Exec(ctx, `UPDATE assignments SET active=false,admin_paused=NOT $2,retired_at=CASE WHEN $2 THEN now() ELSE NULL END WHERE id=$1`, f.AssignmentID, retired)
		require.NoError(t, err)
		_, err = store.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, f.AssignmentID, time.Now().Add(time.Minute))
		want := error(activate.ErrPaused)
		if retired {
			want = activate.ErrRetired
		}
		require.ErrorIs(t, err, want)
		row, err := store.GetAssignment(ctx, f.AssignmentID)
		require.NoError(t, err)
		require.False(t, row.Assignment.Active)
	}
}

func TestActivationReportsResetOnAnotherEnvironment(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	for _, status := range []string{"pending", "running", "rebuilding", "awaiting_approval"} {
		t.Run(status, func(t *testing.T) {
			f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Minute))
			target := randomID(t, "asg")
			_, err := pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at,active) VALUES($1,$2,$3,$4,$5,'digest',now(),false)`, target, f.CampaignID, f.TeamID, f.RevisionID, randomID(t, "cf"))
			require.NoError(t, err)
			seedMatch(t, ctx, pool, target, f.CampaignID, f.TeamID)
			_, err = pool.Exec(ctx, `INSERT INTO reset_requests(id,assignment_id,idempotency_key,requester_kind,requester_subject,status,old_generation) VALUES($1,$2,'reset','team','test',$3,0)`, randomID(t, "reset"), f.AssignmentID, status)
			require.NoError(t, err)
			store := postgres.NewAssignmentRepository(pool)
			_, err = store.ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, target, time.Now().Add(time.Minute))
			if status == "awaiting_approval" {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, activate.ErrResetting)
				row, err := store.GetAssignment(ctx, target)
				require.NoError(t, err)
				require.False(t, row.Assignment.Active)
			}
		})
	}
}

func TestActivationPreservesFailureAndCapsDeadline(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Minute))
	_, err := pool.Exec(ctx, `UPDATE assignments SET active=false,outcome='failed',failure_class='timeout',failure_message='original failure' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = postgres.NewAssignmentRepository(pool).ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, f.AssignmentID, time.Now().Add(2*time.Hour))
	require.NoError(t, err)
	row, err := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, campaign.OutcomeFailed, *row.Assignment.Outcome)
	require.Equal(t, "original failure", row.Assignment.FailureMessage)
	var closes time.Time
	require.NoError(t, pool.QueryRow(ctx, `SELECT window_close_at FROM campaigns WHERE id=$1`, f.CampaignID).Scan(&closes))
	require.Equal(t, closes, row.Assignment.ReadyDeadlineAt)
}

func TestConcurrentActivationLeavesExactlyOneActive(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Minute))
	second := randomID(t, "asg")
	_, err := pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at,active) VALUES($1,$2,$3,$4,$5,'digest',now(),false)`, second, f.CampaignID, f.TeamID, f.RevisionID, randomID(t, "cf"))
	require.NoError(t, err)
	seedMatch(t, ctx, pool, second, f.CampaignID, f.TeamID)
	start := make(chan struct{})
	result := make(chan error, 2)
	for _, id := range []string{f.AssignmentID, second} {
		go func(id string) {
			<-start
			_, err := postgres.NewAssignmentRepository(pool).ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, id, time.Now().Add(time.Minute))
			result <- err
		}(id)
	}
	close(start)
	require.NoError(t, <-result)
	require.NoError(t, <-result)
	var active int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE campaign_id=$1 AND team_id=$2 AND active`, f.CampaignID, f.TeamID).Scan(&active))
	require.Equal(t, 1, active)
	// Completing a pre-reactivation snapshot must not erase newer teardown intent.
	records, err := postgres.NewAssignmentRepository(pool).LoadActive(ctx)
	require.NoError(t, err)
	inactiveID := f.AssignmentID
	row, err := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, second)
	require.NoError(t, err)
	if !row.Assignment.Active {
		inactiveID = second
	}
	old := findRecord(t, records, inactiveID)
	require.True(t, old.SuspendPending)
	_, err = postgres.NewAssignmentRepository(pool).ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, inactiveID, time.Now().Add(time.Minute))
	require.NoError(t, err)
	ok, err := postgres.NewAssignmentRepository(pool).CompleteSuspend(ctx, inactiveID, old.Version)
	require.NoError(t, err)
	require.False(t, ok)
	records, err = postgres.NewAssignmentRepository(pool).LoadActive(ctx)
	require.NoError(t, err)
	require.True(t, findRecord(t, records, inactiveID).SuspendPending)
}

func TestActivationRollsBackSwitchWhenPackageInvalidationFails(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Minute))
	second := randomID(t, "asg")
	_, err := pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at,active) VALUES($1,$2,$3,$4,$5,'digest',now(),false)`, second, f.CampaignID, f.TeamID, f.RevisionID, randomID(t, "cf"))
	require.NoError(t, err)
	seedMatch(t, ctx, pool, second, f.CampaignID, f.TeamID)
	_, err = pool.Exec(ctx, `INSERT INTO provisioned_packages(assignment_id,assignment_version,encrypted_payload,expires_at) VALUES($1,0,'ciphertext',now()+interval '1 hour')`, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO access_leases(assignment_id,peer_id,granted_at,expires_at,tunnel_ip,generation,destination_cidrs) VALUES($1,$2,now(),now()+interval '1 hour','100.64.0.254',0,ARRAY['10.204.1.0/24'])`, f.AssignmentID, randomID(t, "peer"))
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE access_leases SET revoked_at=now(),deregistered_at=now() WHERE assignment_id=$1`, f.AssignmentID)
	})
	_, err = pool.Exec(ctx, `CREATE FUNCTION activation_test_reject_package_delete() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected package invalidation failure'; END $$`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `DROP TRIGGER IF EXISTS activation_test_reject ON provisioned_packages; DROP FUNCTION IF EXISTS activation_test_reject_package_delete()`)
	})
	// Fixture IDs are generated from a fixed prefix and hex bytes, never user input.
	_, err = pool.Exec(ctx, `CREATE TRIGGER activation_test_reject BEFORE DELETE ON provisioned_packages FOR EACH ROW WHEN (OLD.assignment_id='`+f.AssignmentID+`') EXECUTE FUNCTION activation_test_reject_package_delete()`)
	require.NoError(t, err)
	_, err = postgres.NewAssignmentRepository(pool).ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, second, time.Now().Add(time.Minute))
	require.ErrorContains(t, err, "injected package")
	firstRow, err := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.True(t, firstRow.Assignment.Active)
	secondRow, err := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, second)
	require.NoError(t, err)
	require.False(t, secondRow.Assignment.Active)
	var pending bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT suspend_pending FROM assignments WHERE id=$1`, f.AssignmentID).Scan(&pending))
	require.False(t, pending)
	var revoked bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT revoked_at IS NOT NULL FROM access_leases WHERE assignment_id=$1`, f.AssignmentID).Scan(&revoked))
	require.False(t, revoked, "failed switch must not revoke access to the still-active assignment")

}

func TestActivationMigrationQueuesLegacyInactiveAccess(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `CREATE TEMP TABLE assignments(id text,active bool) ON COMMIT DROP;
 CREATE TEMP TABLE access_leases(assignment_id text,revoked_at timestamptz,deregistered_at timestamptz) ON COMMIT DROP;
 CREATE TEMP TABLE provisioned_packages(assignment_id text) ON COMMIT DROP;
 INSERT INTO assignments VALUES('inactive',false),('active',true);
 INSERT INTO access_leases VALUES('inactive',NULL,NULL),('active',NULL,NULL);
 INSERT INTO provisioned_packages VALUES('inactive'),('active');`)
	require.NoError(t, err)
	sql, err := migrations.FS.ReadFile("005_assignment_suspend.sql")
	require.NoError(t, err)
	_, err = tx.Exec(ctx, string(sql))
	require.NoError(t, err)
	var pending, revoked, released bool
	require.NoError(t, tx.QueryRow(ctx, `SELECT suspend_pending,revoked_at IS NOT NULL,deregistered_at IS NOT NULL FROM assignments JOIN access_leases ON assignments.id=access_leases.assignment_id WHERE id='inactive'`).Scan(&pending, &revoked, &released))
	require.True(t, pending)
	require.True(t, revoked)
	require.False(t, released)
	var packages int
	require.NoError(t, tx.QueryRow(ctx, `SELECT count(*) FROM provisioned_packages WHERE assignment_id='inactive'`).Scan(&packages))
	require.Zero(t, packages)
	require.NoError(t, tx.QueryRow(ctx, `SELECT suspend_pending,revoked_at IS NOT NULL FROM assignments JOIN access_leases ON assignments.id=access_leases.assignment_id WHERE id='active'`).Scan(&pending, &revoked))
	require.False(t, pending)
	require.False(t, revoked)
}

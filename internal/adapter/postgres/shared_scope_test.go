package postgres_test

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestLifecycleLocksBothMatchParticipants(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour), true)
	blue := randomID(t, "blue")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,'blue')`, f.CampaignID, blue)
	require.NoError(t, err)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	_, err = tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,assignment_id) VALUES($1,$2,$3)`, "match-"+f.AssignmentID, f.CampaignID, f.AssignmentID)
	require.NoError(t, err)
	for _, seat := range []struct{ team, role string }{{f.TeamID, "red"}, {blue, "blue"}} {
		_, err = tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,$5)`, randomID(t, "seat"), "match-"+f.AssignmentID, f.CampaignID, seat.team, seat.role)
		require.NoError(t, err)
	}
	_, err = tx.Exec(ctx, `UPDATE matches SET finalized=true WHERE id=$1`, "match-"+f.AssignmentID)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))
	repo := postgres.NewAssignmentRepository(pool)
	row, err := repo.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{f.TeamID, blue}, row.Assignment.ParticipantTeams[:])
	candidate, ok, err := repo.LoadCandidate(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.True(t, ok)
	require.Equal(t, row.Assignment.ParticipantTeams, candidate.Assignment.ParticipantTeams)
	held, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer held.Rollback(ctx)
	_, err = held.Exec(ctx, `SELECT team_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR UPDATE`, f.CampaignID, blue)
	require.NoError(t, err)
	bounded, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	_, err = repo.CommitReset(bounded, f.AssignmentID, 1, 1, time.Now().Add(time.Hour))
	require.Error(t, err)
	require.NoError(t, held.Rollback(ctx))
	row, err = repo.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Zero(t, row.Assignment.Generation)
	ok, err = repo.CommitReset(ctx, f.AssignmentID, 1, 1, time.Now().Add(time.Hour))
	require.NoError(t, err)
	require.True(t, ok)
}

func TestLifecycleWithoutFinalizedMatchFailsClosed(t *testing.T) {
	pool := testPool(t)
	f := seedFixture(t, t.Context(), pool, "open", time.Now().Add(time.Hour), true)
	_, err := postgres.NewAssignmentRepository(pool).CommitReset(t.Context(), f.AssignmentID, 1, 1, time.Now().Add(time.Hour))
	require.ErrorContains(t, err, "no valid finalized participant scope")
}

func TestSharedSwitchRespectsPartnerActiveSlot(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour), true)
	blue := randomID(t, "blue")
	otherRed := randomID(t, "red")
	for _, team := range []string{blue, otherRed} {
		_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, team)
		require.NoError(t, err)
	}
	pair := func(id, red string) {
		tx, err := pool.Begin(ctx)
		require.NoError(t, err)
		defer tx.Rollback(ctx)
		_, err = tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,assignment_id) VALUES($1,$2,$3)`, "match-"+id, f.CampaignID, id)
		require.NoError(t, err)
		for _, s := range []struct{ team, role string }{{red, "red"}, {blue, "blue"}} {
			_, err = tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,$5)`, randomID(t, "seat"), "match-"+id, f.CampaignID, s.team, s.role)
			require.NoError(t, err)
		}
		_, err = tx.Exec(ctx, `UPDATE matches SET finalized=true WHERE id=$1`, "match-"+id)
		require.NoError(t, err)
		require.NoError(t, tx.Commit(ctx))
	}
	pair(f.AssignmentID, f.TeamID)
	second := randomID(t, "assign")
	_, err := pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at,active) VALUES($1,$2,$3,$4,$1,'',now(),false)`, second, f.CampaignID, otherRed, f.RevisionID)
	require.NoError(t, err)
	pair(second, otherRed)
	repo := postgres.NewAssignmentRepository(pool)
	_, err = repo.ActivateAssignmentWithDeadline(ctx, f.CampaignID, otherRed, second, time.Now().Add(time.Hour))
	require.Error(t, err)
	var active bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT active FROM assignments WHERE id=$1`, f.AssignmentID).Scan(&active))
	require.True(t, active)
	// The observer can occupy a red seat in another match. Its red-only target
	// must still be refused while it observes this active match.
	observerTarget := randomID(t, "observer-target")
	_, err = pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at,active) VALUES($1,$2,$3,$4,$1,'',now(),false)`, observerTarget, f.CampaignID, blue, f.RevisionID)
	require.NoError(t, err)
	seedMatch(t, ctx, pool, observerTarget, f.CampaignID, blue)
	_, err = repo.ActivateAssignmentWithDeadline(ctx, f.CampaignID, blue, observerTarget, time.Now().Add(time.Hour))
	require.Error(t, err, "participant already observes another red's active match")
	_, err = pool.Exec(ctx, `UPDATE assignments SET active=false WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = repo.ActivateAssignmentWithDeadline(ctx, f.CampaignID, otherRed, second, time.Now().Add(time.Hour))
	require.NoError(t, err)
	_, err = repo.ActivateAssignmentWithDeadline(ctx, f.CampaignID, blue, second, time.Now().Add(time.Hour))
	require.Error(t, err, "viewing blue cannot switch resources")
}

func TestActivationAllowsTokenForeignKeyWhileWaitingForTeam(t *testing.T) {
	pool := testPool(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	f := seedFixture(t, ctx, pool, "open", time.Now().Add(time.Hour))
	held, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer held.Rollback(context.Background())
	var pid int
	require.NoError(t, held.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid))
	_, err = held.Exec(ctx, `SELECT team_id FROM campaign_teams WHERE campaign_id=$1 AND team_id=$2 FOR UPDATE`, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() {
		_, err := postgres.NewAssignmentRepository(pool).ActivateAssignmentWithDeadline(ctx, f.CampaignID, f.TeamID, f.AssignmentID, time.Now().Add(time.Hour))
		done <- err
	}()
	require.Eventually(t, func() bool {
		var b bool
		err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))`, pid).Scan(&b)
		return err == nil && b
	}, time.Second, 10*time.Millisecond)
	// Simulate the FK lock IssueTeamToken takes after obtaining the team row.
	// NOWAIT distinguishes the incompatible UPDATE lock deterministically.
	_, err = held.Exec(ctx, `SELECT id FROM campaigns WHERE id=$1 FOR KEY SHARE NOWAIT`, f.CampaignID)
	require.NoError(t, err)
	require.NoError(t, held.Rollback(ctx))
	require.NoError(t, <-done)
}

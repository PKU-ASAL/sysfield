package postgres_test

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestUserEnrollmentIsIdempotentUnderCampaignCapacityLock(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateCommitted, time.Now().Add(time.Hour), true)
	user, err := postgres.NewIdentityRepository(pool).LoginUser(ctx, "https://issuer.test", randomID(t, "subject"), randomID(t, "student"), "Test", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE users SET status='approved' WHERE id=$1`, user.ID)
	require.NoError(t, err)
	team := "user-" + user.ID
	a := campaign.Assignment{ID: randomID(t, "asg"), CampaignID: f.CampaignID, TeamID: team, ScenarioRevisionID: f.RevisionID, TopologyName: randomID(t, "cf"), ReadyDeadlineAt: time.Now().Add(time.Hour)}
	repo := postgres.NewCampaignRepository(pool)
	var wg sync.WaitGroup
	results := make(chan buildcampaign.AddTeamResult, 2)
	errs := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := repo.AddTeam(ctx, f.CampaignID, buildcampaign.TeamSnapshot{ID: team, Name: "Test", MemberUserID: user.ID}, []buildcampaign.AssignmentCommit{{Assignment: a}})
			results <- result
			errs <- err
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
	created := 0
	for result := range results {
		require.Equal(t, team, result.TeamID)
		require.Equal(t, 1, result.AssignmentCount)
		if result.Created {
			created++
		}
	}
	require.Equal(t, 1, created)
	var teams, assignments, events int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM campaign_teams WHERE campaign_id=$1 AND member_user_id=$2`, f.CampaignID, user.ID).Scan(&teams))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE campaign_id=$1 AND team_id=$2`, f.CampaignID, team).Scan(&assignments))
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignment_events WHERE assignment_id=$1 AND reason='enrolled'`, a.ID).Scan(&events))
	require.Equal(t, 1, teams)
	require.Equal(t, 1, assignments)
	require.Equal(t, 1, events)
}

func TestUserEnrollmentRejectsPendingAndFullCampaignWithoutWrites(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateCommitted, time.Now().Add(time.Hour), true)
	user, err := postgres.NewIdentityRepository(pool).LoginUser(ctx, "https://issuer.test", randomID(t, "subject"), randomID(t, "student"), "Pending", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	team := "user-" + user.ID
	a := campaign.Assignment{ID: randomID(t, "asg"), CampaignID: f.CampaignID, TeamID: team, ScenarioRevisionID: f.RevisionID, TopologyName: randomID(t, "cf"), ReadyDeadlineAt: time.Now().Add(time.Hour)}
	repo := postgres.NewCampaignRepository(pool)
	input := buildcampaign.TeamSnapshot{ID: team, Name: "Pending", MemberUserID: user.ID}
	assignments := []buildcampaign.AssignmentCommit{{Assignment: a}}
	_, err = repo.AddTeam(ctx, f.CampaignID, input, assignments)
	require.ErrorIs(t, err, buildcampaign.ErrInvalidCampaign)
	_, err = pool.Exec(ctx, `UPDATE users SET status='approved' WHERE id=$1`, user.ID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET max_teams=1 WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	_, err = repo.AddTeam(ctx, f.CampaignID, input, assignments)
	require.ErrorIs(t, err, buildcampaign.ErrTeamLimit)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM campaign_teams WHERE campaign_id=$1 AND member_user_id=$2`, f.CampaignID, user.ID).Scan(&count))
	require.Zero(t, count)
}

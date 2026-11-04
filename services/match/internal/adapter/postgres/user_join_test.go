package postgres_test

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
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
	_, err = pool.Exec(ctx, `UPDATE campaigns SET access_code_hash='code-hash' WHERE id=$1`, f.CampaignID)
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
			result, err := repo.AddTeam(ctx, f.CampaignID, buildcampaign.TeamSnapshot{ID: team, Name: "Test", MemberUserID: user.ID, AccessCodeHash: "code-hash"}, []buildcampaign.AssignmentCommit{{Assignment: a}})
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
	_, err = pool.Exec(ctx, `UPDATE campaigns SET access_code_hash='code-hash' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE users SET status='pending' WHERE id=$1`, user.ID)
	require.NoError(t, err)
	team := "user-" + user.ID
	a := campaign.Assignment{ID: randomID(t, "asg"), CampaignID: f.CampaignID, TeamID: team, ScenarioRevisionID: f.RevisionID, TopologyName: randomID(t, "cf"), ReadyDeadlineAt: time.Now().Add(time.Hour)}
	repo := postgres.NewCampaignRepository(pool)
	input := buildcampaign.TeamSnapshot{ID: team, Name: "Pending", MemberUserID: user.ID, AccessCodeHash: "code-hash"}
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

func TestFirstUserEnrollmentRequiresCampaignCode(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateCommitted, time.Now().Add(time.Hour), true)
	user, err := postgres.NewIdentityRepository(pool).LoginUser(ctx, "https://issuer.test", randomID(t, "subject"), randomID(t, "student"), "Test", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE users SET status='approved' WHERE id=$1`, user.ID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET access_code_hash='configured-code-hash' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	_, err = postgres.NewCampaignRepository(pool).AddTeam(ctx, f.CampaignID, buildcampaign.TeamSnapshot{ID: "user-" + user.ID, Name: "Test", MemberUserID: user.ID}, nil)
	require.Error(t, err, "approved users must not enroll without a campaign code")
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM campaign_teams WHERE campaign_id=$1 AND member_user_id=$2`, f.CampaignID, user.ID).Scan(&count))
	require.Zero(t, count)
}

func TestEnrollmentCodeRotationAndReentry(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateCommitted, time.Now().Add(time.Hour), true)
	user, err := postgres.NewIdentityRepository(pool).LoginUser(ctx, "https://issuer.test", randomID(t, "subject"), randomID(t, "student"), "Test", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE users SET status='approved' WHERE id=$1`, user.ID)
	require.NoError(t, err)
	repo := postgres.NewCampaignRepository(pool)
	input := buildcampaign.TeamSnapshot{ID: "user-" + user.ID, Name: "Test", MemberUserID: user.ID, AccessCodeHash: "old-hash"}
	// An unconfigured campaign cannot accept any code.
	_, err = repo.AddTeam(ctx, f.CampaignID, input, nil)
	require.Error(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET access_code_hash='current-hash' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	_, err = repo.AddTeam(ctx, f.CampaignID, input, nil)
	require.Error(t, err)
	input.AccessCodeHash = "current-hash"
	assignments := []buildcampaign.AssignmentCommit{{Assignment: campaign.Assignment{ID: randomID(t, "asg"), CampaignID: f.CampaignID, TeamID: input.ID, ScenarioRevisionID: f.RevisionID, TopologyName: randomID(t, "cf"), ReadyDeadlineAt: time.Now().Add(time.Hour)}}}
	first, err := repo.AddTeam(ctx, f.CampaignID, input, assignments)
	require.NoError(t, err)
	require.True(t, first.Created)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET access_code_hash='rotated-hash',max_teams=1 WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	input.AccessCodeHash = ""
	again, err := repo.AddTeam(ctx, f.CampaignID, input, nil)
	require.NoError(t, err)
	require.False(t, again.Created)
	require.Equal(t, first.TeamID, again.TeamID)
	_, err = pool.Exec(ctx, `UPDATE users SET status='suspended' WHERE id=$1`, user.ID)
	require.NoError(t, err)
	_, err = repo.AddTeam(ctx, f.CampaignID, input, nil)
	require.Error(t, err)
}

func TestAdversarialUserJoinsWithoutCreatingEnvironment(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateDraft, time.Now().Add(time.Hour), true)
	_, err := pool.Exec(ctx, `UPDATE campaigns SET mode='adversarial',state='committed',access_code_hash='code-hash' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	identities := postgres.NewIdentityRepository(pool)
	user, err := identities.LoginUser(ctx, "https://issuer.test", randomID(t, "subject"), randomID(t, "student"), "Test", "", json.RawMessage(`{}`), "")
	require.NoError(t, err)
	service := buildcampaign.New(postgres.NewScenarioStore(pool), postgres.NewCampaignRepository(pool))
	result, err := service.AddTeam(ctx, []byte("test-master-key"), buildcampaign.AddTeamInput{CampaignID: f.CampaignID, MemberUserID: user.ID, Name: user.Name, AccessCodeHash: "code-hash"})
	require.NoError(t, err)
	require.Zero(t, result.AssignmentCount)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM match_seats WHERE campaign_id=$1 AND team_id=$2`, f.CampaignID, result.TeamID).Scan(&count))
	require.Zero(t, count)
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM assignments WHERE campaign_id=$1 AND team_id=$2`, f.CampaignID, result.TeamID).Scan(&count))
	require.Zero(t, count)
	entries, err := identities.ListAvailableCampaigns(ctx, user.ID)
	require.NoError(t, err)
	found := false
	for _, entry := range entries {
		if entry.ID == f.CampaignID {
			found = true
			require.True(t, entry.Joined)
			require.True(t, entry.WaitingForPairing)
			require.Equal(t, "adversarial", entry.Mode)
		}
	}
	require.True(t, found)
	members, err := identities.Memberships(ctx, user.ID)
	require.NoError(t, err)
	require.Len(t, members, 1)
	require.True(t, members[0].WaitingForPairing)
	_, err = service.CreatePairing(ctx, []byte("test-master-key"), buildcampaign.PairingInput{CampaignID: f.CampaignID, RedTeamID: result.TeamID, BlueTeamID: f.TeamID, RevisionIDs: []string{f.RevisionID}})
	require.NoError(t, err)
	members, err = identities.Memberships(ctx, user.ID)
	require.NoError(t, err)
	require.False(t, members[0].WaitingForPairing)
	entries, err = identities.ListAvailableCampaigns(ctx, user.ID)
	require.NoError(t, err)
	for _, entry := range entries {
		if entry.ID == f.CampaignID {
			require.False(t, entry.WaitingForPairing)
			require.Equal(t, 1, entry.AssignmentCount)
		}
	}

}

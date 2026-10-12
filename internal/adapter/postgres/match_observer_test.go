package postgres_test

import (
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestOffensiveMatchObserverCanBindAndRevoke(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateCommitted, time.Now().Add(time.Hour))
	blue := randomID(t, "blue")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, blue)
	require.NoError(t, err)
	groupID := campaign.DeriveMatchGroupID(f.CampaignID, f.TeamID)
	_, err = pool.Exec(ctx, `INSERT INTO match_groups(id,campaign_id,red_team_id) VALUES($1,$2,$3)`, groupID, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO match_group_environments(match_group_id,campaign_id,assignment_id,scenario_revision_id,ordinal) VALUES($1,$2,$3,$4,0)`, groupID, f.CampaignID, f.AssignmentID, f.RevisionID)
	require.NoError(t, err)
	repo := postgres.NewCampaignRepository(pool)
	require.NoError(t, repo.SetObserver(ctx, f.CampaignID, groupID, blue))
	groups, err := repo.ListGroups(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Equal(t, blue, groups[0].BlueTeamID)
	require.Error(t, repo.SetObserver(ctx, f.CampaignID, groupID, f.TeamID))
	require.Error(t, repo.SetObserver(ctx, f.CampaignID, groupID, "unknown-team"))
	require.NoError(t, repo.SetObserver(ctx, f.CampaignID, groupID, ""))
	groups, err = repo.ListGroups(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Empty(t, groups[0].BlueTeamID)
}

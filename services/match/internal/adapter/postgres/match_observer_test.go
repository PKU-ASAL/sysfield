package postgres_test

import (
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestOffensiveMatchObserverCanBindAndRevoke(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateCommitted, time.Now().Add(time.Hour))
	blue := randomID(t, "blue")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, blue)
	require.NoError(t, err)
	groupID := campaign.DeriveOffensiveMatchID(f.CampaignID, f.TeamID)
	repo := postgres.NewCampaignRepository(pool)
	require.NoError(t, repo.SetObserver(ctx, f.CampaignID, groupID, blue))
	groups, err := repo.ListMatches(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Equal(t, blue, groups[0].BlueTeamID)
	require.Error(t, repo.SetObserver(ctx, f.CampaignID, groupID, f.TeamID))
	require.Error(t, repo.SetObserver(ctx, f.CampaignID, groupID, "unknown-team"))
	require.NoError(t, repo.SetObserver(ctx, f.CampaignID, groupID, ""))
	groups, err = repo.ListMatches(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Empty(t, groups[0].BlueTeamID)
}

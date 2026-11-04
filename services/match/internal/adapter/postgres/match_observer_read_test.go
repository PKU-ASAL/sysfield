package postgres_test

import (
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestMatchObserverAppearsInContestantAssignmentReadModel(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	blue := randomID(t, "blue")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, blue)
	require.NoError(t, err)
	groupID := campaign.DeriveOffensiveMatchID(f.CampaignID, f.TeamID)
	require.NoError(t, postgres.NewCampaignRepository(pool).SetObserver(ctx, f.CampaignID, groupID, blue))
	repo := postgres.NewAssignmentRepository(pool)
	rows, err := repo.ListAssignmentsForTeam(ctx, f.CampaignID, blue)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, blue, rows[0].Assignment.BlueTeamID)
	require.NoError(t, postgres.NewCampaignRepository(pool).SetObserver(ctx, f.CampaignID, groupID, ""))
	rows, err = repo.ListAssignmentsForTeam(ctx, f.CampaignID, blue)
	require.NoError(t, err)
	require.Empty(t, rows)
}

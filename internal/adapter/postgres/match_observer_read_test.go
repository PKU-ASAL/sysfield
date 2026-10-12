package postgres_test

import (
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestMatchObserverAppearsInContestantAssignmentReadModel(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	blue := randomID(t, "blue")
	_, err := pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,$2,$2)`, f.CampaignID, blue)
	require.NoError(t, err)
	groupID := campaign.DeriveMatchGroupID(f.CampaignID, f.TeamID)
	_, err = pool.Exec(ctx, `INSERT INTO match_groups(id,campaign_id,red_team_id,blue_team_id) VALUES($1,$2,$3,$4)`, groupID, f.CampaignID, f.TeamID, blue)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO match_group_environments(match_group_id,campaign_id,assignment_id,scenario_revision_id,ordinal) VALUES($1,$2,$3,$4,0)`, groupID, f.CampaignID, f.AssignmentID, f.RevisionID)
	require.NoError(t, err)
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

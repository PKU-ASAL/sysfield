package postgres_test

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestObservationReferencesAreIdempotentAndKeepHistoricalGeneration(t *testing.T) {
	ctx := context.Background()
	pool := testPool(t)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	topology, err := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 0)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, "UPDATE assignments SET topology_name=$1 WHERE id=$2", topology, f.AssignmentID)
	require.NoError(t, err)
	groupID := campaign.DeriveMatchGroupID(f.CampaignID, f.TeamID)
	_, err = pool.Exec(ctx, `INSERT INTO match_groups(id,campaign_id,red_team_id) VALUES($1,$2,$3)`, groupID, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO match_group_environments(match_group_id,campaign_id,assignment_id,scenario_revision_id,ordinal) VALUES($1,$2,$3,$4,0)`, groupID, f.CampaignID, f.AssignmentID, f.RevisionID)
	require.NoError(t, err)
	store := postgres.NewAssignmentRepository(pool)
	_, err = store.RegisterObservation(ctx, topology)
	require.NoError(t, err)
	_, err = store.RegisterObservation(ctx, topology)
	require.NoError(t, err)
	rows, err := store.ListObservations(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "campaigns/observations/"+topology, rows[0].ExternalRef)
	next, _ := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 1)
	_, err = pool.Exec(ctx, "UPDATE assignments SET generation=1,topology_name=$1 WHERE id=$2", next, f.AssignmentID)
	require.NoError(t, err)
	_, err = store.RegisterObservation(ctx, topology)
	require.NoError(t, err)
	_, err = store.RegisterObservation(ctx, next)
	require.NoError(t, err)
	rows, err = store.ListObservations(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	future, _ := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 2)
	_, err = store.RegisterObservation(ctx, future)
	require.Error(t, err)
	_, err = store.RegisterObservation(ctx, "../../unknown")
	require.Error(t, err)
}

func TestObservationTenantComesFromAssignmentMatchMembership(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	topology, err := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 0)
	require.NoError(t, err)
	groupID := campaign.DeriveMatchPairID(f.CampaignID, f.TeamID, "blue-team")
	_, err = pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,'blue-team','Blue')`, f.CampaignID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO match_groups(id,campaign_id,red_team_id,blue_team_id) VALUES($1,$2,$3,'blue-team')`, groupID, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `INSERT INTO match_group_environments(match_group_id,campaign_id,assignment_id,scenario_revision_id,ordinal) VALUES($1,$2,$3,$4,0)`, groupID, f.CampaignID, f.AssignmentID, f.RevisionID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET topology_name=$1 WHERE id=$2`, topology, f.AssignmentID)
	require.NoError(t, err)
	tenant, err := postgres.NewAssignmentRepository(pool).RegisterObservation(ctx, topology)
	require.NoError(t, err)
	require.Equal(t, groupID, tenant)
}

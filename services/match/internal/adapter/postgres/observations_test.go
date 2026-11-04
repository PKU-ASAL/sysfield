package postgres_test

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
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
	f := seedFixture(t, ctx, pool, campaign.StateDraft, time.Now().Add(time.Hour), true)
	topology, err := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 0)
	require.NoError(t, err)
	groupID := campaign.DeriveAdversarialMatchID(f.CampaignID, f.TeamID, "blue-team")
	_, err = pool.Exec(ctx, `INSERT INTO campaign_teams(campaign_id,team_id,name) VALUES($1,'blue-team','Blue')`, f.CampaignID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET mode='adversarial',state='open' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, `INSERT INTO matches(id,campaign_id,red_team_id,blue_team_id) VALUES($1,$2,$3,'blue-team')`, groupID, f.CampaignID, f.TeamID)
	require.NoError(t, err)
	for _, seat := range []struct{ team, role string }{{f.TeamID, "red"}, {"blue-team", "blue"}} {
		_, err = tx.Exec(ctx, `INSERT INTO match_seats(id,match_id,campaign_id,team_id,role) VALUES($1,$2,$3,$4,$5)`, groupID+"-"+seat.role, groupID, f.CampaignID, seat.team, seat.role)
		require.NoError(t, err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO match_environments(match_id,campaign_id,assignment_id,scenario_revision_id,ordinal) VALUES($1,$2,$3,$4,0)`, groupID, f.CampaignID, f.AssignmentID, f.RevisionID)
	require.NoError(t, err)
	require.NoError(t, tx.Commit(ctx))
	_, err = pool.Exec(ctx, `UPDATE assignments SET topology_name=$1 WHERE id=$2`, topology, f.AssignmentID)
	require.NoError(t, err)
	tenant, err := postgres.NewAssignmentRepository(pool).RegisterObservation(ctx, topology)
	require.NoError(t, err)
	require.Equal(t, groupID, tenant)
}

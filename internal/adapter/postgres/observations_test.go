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
	store := postgres.NewAssignmentRepository(pool)
	require.NoError(t, store.RegisterObservation(ctx, topology))
	require.NoError(t, store.RegisterObservation(ctx, topology))
	rows, err := store.ListObservations(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, "campaigns/observations/"+topology, rows[0].ExternalRef)
	next, _ := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 1)
	_, err = pool.Exec(ctx, "UPDATE assignments SET generation=1,topology_name=$1 WHERE id=$2", next, f.AssignmentID)
	require.NoError(t, err)
	require.NoError(t, store.RegisterObservation(ctx, topology))
	require.NoError(t, store.RegisterObservation(ctx, next))
	rows, err = store.ListObservations(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Len(t, rows, 2)
	future, _ := campaign.DeriveTopologyName(f.CampaignID, f.TeamID, f.RevisionID, 2)
	require.Error(t, store.RegisterObservation(ctx, future))
	require.Error(t, store.RegisterObservation(ctx, "../../unknown"))
}

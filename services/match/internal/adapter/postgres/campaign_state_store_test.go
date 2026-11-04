package postgres_test

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestCampaignStateStoreArchivesAndBumpsVersion(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewCampaignRepository(pool)

	campaignID := randomID(t, "camp")
	_, err := pool.Exec(ctx, `
		INSERT INTO campaigns (id, name, state, window_open_at, window_close_at)
		VALUES ($1, 'test campaign', $2, now(), now() + interval '1 hour')
	`, campaignID, string(campaign.StateClosed))
	require.NoError(t, err)

	// Read back before archiving: closed, version 1.
	c, version, err := store.GetCampaign(ctx, campaignID)
	require.NoError(t, err)
	require.Equal(t, campaign.StateClosed, c.State)
	require.Equal(t, campaignID, c.ID)
	require.Equal(t, int64(1), version)
	require.Equal(t, int64(1), c.Version)

	// Archive: the conditional UPDATE lands and bumps the version.
	ok, err := store.UpdateCampaignState(ctx, campaignID, campaign.StateArchived, version)
	require.NoError(t, err)
	require.True(t, ok)

	c, version, err = store.GetCampaign(ctx, campaignID)
	require.NoError(t, err)
	require.Equal(t, campaign.StateArchived, c.State)
	require.Equal(t, int64(2), version)
}

func TestCampaignStateStoreGetCampaignNotFoundReturnsSentinel(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewCampaignRepository(pool)

	_, _, err := store.GetCampaign(ctx, randomID(t, "missing"))
	require.ErrorIs(t, err, campaign.ErrNotFound)
}

func TestCampaignStateStoreLostCASReturnsOkFalse(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewCampaignRepository(pool)

	campaignID := randomID(t, "camp")
	_, err := pool.Exec(ctx, `
		INSERT INTO campaigns (id, name, state, window_open_at, window_close_at)
		VALUES ($1, 'test campaign', $2, now(), now() + interval '1 hour')
	`, campaignID, string(campaign.StateClosed))
	require.NoError(t, err)

	// The first writer archives at the version the row was created with.
	ok, err := store.UpdateCampaignState(ctx, campaignID, campaign.StateArchived, 1)
	require.NoError(t, err)
	require.True(t, ok)

	// A second writer, racing with the now-stale version, loses cleanly:
	// ok=false, no error, and the state it would have written never lands.
	ok, err = store.UpdateCampaignState(ctx, campaignID, campaign.StateArchived, 1)
	require.NoError(t, err)
	require.False(t, ok)

	c, version, err := store.GetCampaign(ctx, campaignID)
	require.NoError(t, err)
	require.Equal(t, campaign.StateArchived, c.State)
	require.Equal(t, int64(2), version, "a lost CAS must not advance the version again")
}

func TestOpenCampaignRearmsOnlyActivePendingAssignments(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewCampaignRepository(pool)
	f := seedFixture(t, ctx, pool, campaign.StateCommitted, time.Now().Add(-time.Hour))
	deadline := time.Now().Add(30 * time.Minute).UTC()

	ok, err := store.OpenCampaign(ctx, f.CampaignID, 1, deadline)
	require.NoError(t, err)
	require.True(t, ok)

	c, _, err := store.GetCampaign(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Equal(t, campaign.StateOpen, c.State)
	var got time.Time
	require.NoError(t, pool.QueryRow(ctx, `SELECT ready_deadline_at FROM assignments WHERE id=$1`, f.AssignmentID).Scan(&got))
	require.WithinDuration(t, deadline, got, time.Second)
}

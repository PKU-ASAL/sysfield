package postgres_test

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/lifecycle"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestArchiveExpiredAndPersistentCode(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	store := postgres.NewCampaignStateStore(pool)
	reader := postgres.NewReader(pool)
	first, err := reader.SaveAccessCode(ctx, f.CampaignID, "hash", "ciphertext", false)
	require.NoError(t, err)
	second, err := reader.SaveAccessCode(ctx, f.CampaignID, "another", "another", false)
	require.NoError(t, err)
	require.Equal(t, first, second)
	got, err := reader.ReadAccessCode(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Equal(t, first, got)
	now := time.Now()
	ids, err := lifecycle.New(store, func() time.Time { return now }).Expire(ctx)
	require.NoError(t, err)
	require.NotContains(t, ids, f.CampaignID)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET window_close_at=$2 WHERE id=$1`, f.CampaignID, now)
	require.NoError(t, err)
	ids, err = lifecycle.New(store, func() time.Time { return now }).Expire(ctx)
	require.NoError(t, err)
	require.Contains(t, ids, f.CampaignID)
	c, version, err := store.GetCampaign(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Equal(t, campaign.StateArchived, c.State)
	ids, err = lifecycle.New(store, func() time.Time { return now }).Expire(ctx)
	require.NoError(t, err)
	require.NotContains(t, ids, f.CampaignID)
	_, version2, err := store.GetCampaign(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Equal(t, version, version2)
}

func TestAccessCodeReusableForMultipleStudents(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	r := postgres.NewReader(pool)
	a := postgres.NewAuthStore(pool)
	_, err := r.SaveAccessCode(ctx, f.CampaignID, "reusable-"+f.CampaignID, "ciphertext", false)
	require.NoError(t, err)
	for i := 0; i < 2; i++ {
		id, err := a.FindAccessCampaign(ctx, "reusable-"+f.CampaignID)
		require.NoError(t, err)
		require.Equal(t, f.CampaignID, id)
	}
	code, err := r.ReadAccessCode(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Equal(t, "reusable-"+f.CampaignID, code.Hash)
}

package postgres_test

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/lifecycle"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/provision"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestArchiveExpiredAndPersistentCode(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	store := postgres.NewCampaignRepository(pool)
	reader := newReadFixture(pool)
	first, err := reader.SaveAccessCode(ctx, f.CampaignID, "hash", "ciphertext", false)
	require.NoError(t, err)
	second, err := reader.SaveAccessCode(ctx, f.CampaignID, "another", "another", false)
	require.NoError(t, err)
	require.Equal(t, first, second)
	got, err := reader.ReadAccessCode(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Equal(t, first, got)
	now := time.Now()
	ids, err := lifecycle.New(store, func() time.Time { return now }, 30*time.Minute).Expire(ctx)
	require.NoError(t, err)
	require.NotContains(t, ids, f.CampaignID)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET window_close_at=$2 WHERE id=$1`, f.CampaignID, now)
	require.NoError(t, err)
	ids, err = lifecycle.New(store, func() time.Time { return now }, 30*time.Minute).Expire(ctx)
	require.NoError(t, err)
	require.Contains(t, ids, f.CampaignID)
	c, version, err := store.GetCampaign(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Equal(t, campaign.StateArchived, c.State)
	ids, err = lifecycle.New(store, func() time.Time { return now }, 30*time.Minute).Expire(ctx)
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
	r := newReadFixture(pool)
	a := postgres.NewIdentityRepository(pool)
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

func TestPackagePersistenceAndRevocation(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	assignments := postgres.NewAssignmentRepository(pool)
	row, err := assignments.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET active=true,outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	packages := postgres.NewPackageStore(pool, []byte("test-encryption-key"))
	record := provision.Record{Version: row.Version, ExpiresAt: time.Now().Add(time.Hour), Payload: provision.Package{WireGuardConfig: "private-wireguard-material"}}
	require.NoError(t, packages.SavePackage(ctx, f.AssignmentID, record))
	loaded, err := packages.ReadPackage(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, record.Payload, loaded.Payload)
	var raw []byte
	require.NoError(t, pool.QueryRow(ctx, `SELECT encrypted_payload FROM provisioned_packages WHERE assignment_id=$1`, f.AssignmentID).Scan(&raw))
	require.NotContains(t, string(raw), "private-wireguard-material")
	_, err = postgres.NewAccessStore(pool).RevokeLease(ctx, f.AssignmentID)
	require.NoError(t, err)
	_, err = packages.ReadPackage(ctx, f.AssignmentID)
	require.ErrorIs(t, err, provision.ErrNotPrepared)
}

func TestSavePackageRejectsArchivedAssignment(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	assignments := postgres.NewAssignmentRepository(pool)
	row, err := assignments.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE assignments SET active=true,outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET state='archived' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)

	err = postgres.NewPackageStore(pool, []byte("test-encryption-key")).SavePackage(ctx, f.AssignmentID, provision.Record{
		Version:   row.Version,
		ExpiresAt: time.Now().Add(time.Hour),
		Payload:   provision.Package{WireGuardConfig: "must-not-persist"},
	})
	require.ErrorIs(t, err, provision.ErrNotPrepared)
}

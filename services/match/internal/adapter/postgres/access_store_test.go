package postgres_test

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// TestAccessLeaseGrantRoundTrips exercises the access store's lease write/read
// pair against a real database: a saved lease reads back active with its peer
// id and granted timestamp intact.
func TestAccessLeaseGrantRoundTrips(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAccessStore(pool)

	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(30*time.Minute))
	_, readyErr := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, readyErr)
	// A live lease holds its address until deregistration is confirmed, so this
	// test hands it back rather than leaving the pool depleted for later tests.
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "UPDATE access_leases SET revoked_at=now(),deregistered_at=now() WHERE assignment_id=$1", f.AssignmentID)
	})

	grantedAt := time.Now().UTC().Truncate(time.Millisecond)
	allocated, err := store.ReserveLease(ctx, coreaccess.AccessLease{
		AssignmentID:     f.AssignmentID,
		PeerID:           "peer-" + f.AssignmentID,
		GrantedAt:        grantedAt,
		ExpiresAt:        time.Now().Add(time.Hour),
		State:            coreaccess.LeaseGranted,
		DestinationCIDRs: []string{"10.204.1.0/24"},
	})
	require.NoError(t, err)

	require.NotEmpty(t, allocated.TunnelIP)
	lease, err := store.ReadLease(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, f.AssignmentID, lease.AssignmentID)
	require.Equal(t, "peer-"+f.AssignmentID, lease.PeerID)
	require.Equal(t, coreaccess.LeaseGranted, lease.State)
	require.True(t, lease.RevokedAt.IsZero())
	require.False(t, lease.Revoked())
	require.WithinDuration(t, grantedAt, lease.GrantedAt, time.Second)
}

func TestReserveLeaseRejectsArchivedAssignment(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(30*time.Minute))
	_, readyErr := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, readyErr)
	_, err := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE campaigns SET state='archived' WHERE id=$1`, f.CampaignID)
	require.NoError(t, err)

	_, err = postgres.NewAccessStore(pool).ReserveLease(ctx, coreaccess.AccessLease{
		AssignmentID:     f.AssignmentID,
		PeerID:           "peer-archived-" + f.AssignmentID,
		GrantedAt:        time.Now(),
		ExpiresAt:        time.Now().Add(time.Hour),
		State:            coreaccess.LeaseGranted,
		Generation:       0,
		DestinationCIDRs: []string{"10.204.1.0/24"},
	})
	require.Error(t, err, "archive after readiness observation must block lease persistence")
}

// TestAccessLeaseRevokeIsIdempotent pins the port contract that RevokeLease
// documents: revoking once removes the active lease and returns its peer id,
// and revoking the same assignment again is a no-op (empty peer id), not an
// error.
func TestAccessLeaseRevokeIsIdempotent(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAccessStore(pool)

	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(30*time.Minute))
	_, readyErr := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, readyErr)

	_, err := store.ReserveLease(ctx, coreaccess.AccessLease{
		AssignmentID:     f.AssignmentID,
		PeerID:           "peer-" + f.AssignmentID,
		GrantedAt:        time.Now(),
		ExpiresAt:        time.Now().Add(time.Hour),
		State:            coreaccess.LeaseGranted,
		DestinationCIDRs: []string{"10.204.1.0/24"},
	})
	require.NoError(t, err)

	peerIDs, err := store.RevokeLease(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, []string{"peer-" + f.AssignmentID}, peerIDs)
	_, err = store.ReadLease(ctx, f.AssignmentID)
	require.ErrorIs(t, err, query.ErrNotFound, "a revoked lease must no longer read back as active")

	// Until deletion is confirmed, a repeated revoke must return the pending peer.
	again, err := store.RevokeLease(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, peerIDs, again)
	// Confirmation makes subsequent revocation a no-op.
	require.NoError(t, store.MarkDeregistered(ctx, peerIDs))
	peerIDs, err = store.RevokeLease(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Empty(t, peerIDs)
}

// TestAccessStoreReadsAssignmentAndCampaignState covers the two read ports the
// grant flow gates on: GetAssignment returns the seeded assignment and
// GetCampaignState returns its state, both mapping absence to the core
// not-found sentinel.
func TestAccessStoreReadsAssignmentAndCampaignState(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	store := postgres.NewAccessStore(pool)

	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(30*time.Minute))
	_, readyErr := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, readyErr)

	assignment, err := store.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, f.AssignmentID, assignment.ID)
	require.Equal(t, f.CampaignID, assignment.CampaignID)
	require.Equal(t, f.TeamID, assignment.TeamID)
	require.Equal(t, f.RevisionID, assignment.ScenarioRevisionID)

	campaignRecord, err := store.GetCampaignState(ctx, f.CampaignID)
	require.NoError(t, err)
	require.Equal(t, campaign.StateOpen, campaignRecord.State)

	_, err = store.GetAssignment(ctx, randomID(t, "missing"))
	require.ErrorIs(t, err, campaign.ErrNotFound)

	_, err = store.GetCampaignState(ctx, randomID(t, "missing"))
	require.ErrorIs(t, err, campaign.ErrNotFound)
}

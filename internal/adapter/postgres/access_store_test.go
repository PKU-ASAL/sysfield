package postgres_test

import (
	"context"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	coreaccess "github.com/pku-asal/cyberfield/internal/core/access"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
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

	grantedAt := time.Now().UTC().Truncate(time.Millisecond)
	err := store.SaveLease(ctx, coreaccess.AccessLease{
		AssignmentID: f.AssignmentID,
		PeerID:       "peer-pub-key",
		GrantedAt:    grantedAt,
		ExpiresAt:    time.Now().Add(time.Hour),
		State:        coreaccess.LeaseGranted,
	})
	require.NoError(t, err)

	lease, err := store.ReadLease(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, f.AssignmentID, lease.AssignmentID)
	require.Equal(t, "peer-pub-key", lease.PeerID)
	require.Equal(t, coreaccess.LeaseGranted, lease.State)
	require.True(t, lease.RevokedAt.IsZero())
	require.False(t, lease.Revoked())
	require.WithinDuration(t, grantedAt, lease.GrantedAt, time.Second)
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

	require.NoError(t, store.SaveLease(ctx, coreaccess.AccessLease{
		AssignmentID: f.AssignmentID,
		PeerID:       "peer-pub-key",
		GrantedAt:    time.Now(),
		ExpiresAt:    time.Now().Add(time.Hour),
		State:        coreaccess.LeaseGranted,
	}))

	peerIDs, err := store.RevokeLease(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, []string{"peer-pub-key"}, peerIDs)
	_, err = store.ReadLease(ctx, f.AssignmentID)
	require.ErrorIs(t, err, postgres.ErrNotFound, "a revoked lease must no longer read back as active")

	// A second revoke of an already-revoked lease is not an error and returns
	// no peer — there is no active lease to revoke.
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

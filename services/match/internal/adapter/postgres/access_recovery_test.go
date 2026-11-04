package postgres_test

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

// seedLease writes the row a grant would have persisted, so the recovery query
// can be exercised against the real schema. Recovery is a read path: it must
// never be the thing that creates a lease, so the fixture states the stored row
// directly instead of replaying a grant.
func seedLease(t *testing.T, ctx context.Context, pool *pgxpool.Pool, f fixture, peerID, tunnelIP string, generation int, expiresAt time.Time) {
	t.Helper()
	_, err := pool.Exec(ctx, `INSERT INTO access_leases(assignment_id,peer_id,granted_at,expires_at,tunnel_ip,generation,destination_cidrs)
		VALUES($1,$2,now(),$3,$4,$5,$6)`, f.AssignmentID, peerID, expiresAt, tunnelIP, generation, []string{"10.204.1.0/24"})
	require.NoError(t, err)
	// A live lease holds its address until deregistration is confirmed, so a
	// test that seeds one must hand it back or the next test cannot allocate.
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "UPDATE access_leases SET revoked_at=now(),deregistered_at=now() WHERE assignment_id=$1", f.AssignmentID)
	})
}

// TestRecoverySelectsOnlyEligiblePersistedLeases pins the database half of the
// recovery contract: every rule that decides whether a peer comes back is
// enforced by the query, not only by the caller that reads it.
func TestRecoverySelectsOnlyEligiblePersistedLeases(t *testing.T) {
	expiresAt := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	cases := []struct {
		name   string
		mutate func(t *testing.T, ctx context.Context, pool *pgxpool.Pool, f fixture, peerID string)
		want   bool
	}{
		{name: "live lease", want: true},
		{
			name: "revoked",
			mutate: func(t *testing.T, ctx context.Context, pool *pgxpool.Pool, _ fixture, peerID string) {
				_, err := pool.Exec(ctx, "UPDATE access_leases SET revoked_at=now() WHERE peer_id=$1", peerID)
				require.NoError(t, err)
			},
		},
		{
			name: "revoked and deregistered",
			mutate: func(t *testing.T, ctx context.Context, pool *pgxpool.Pool, _ fixture, peerID string) {
				_, err := pool.Exec(ctx, "UPDATE access_leases SET revoked_at=now(),deregistered_at=now() WHERE peer_id=$1", peerID)
				require.NoError(t, err)
			},
		},
		{
			name: "expired",
			mutate: func(t *testing.T, ctx context.Context, pool *pgxpool.Pool, _ fixture, peerID string) {
				_, err := pool.Exec(ctx, "UPDATE access_leases SET expires_at=now()-interval '1 minute' WHERE peer_id=$1", peerID)
				require.NoError(t, err)
			},
		},
		{
			name: "campaign no longer open",
			mutate: func(t *testing.T, ctx context.Context, pool *pgxpool.Pool, f fixture, _ string) {
				_, err := pool.Exec(ctx, "UPDATE campaigns SET state=$2 WHERE id=$1", f.CampaignID, string(campaign.StateClosed))
				require.NoError(t, err)
			},
		},
		{
			name: "campaign window already closed",
			mutate: func(t *testing.T, ctx context.Context, pool *pgxpool.Pool, f fixture, _ string) {
				_, err := pool.Exec(ctx, "UPDATE campaigns SET window_open_at=now()-interval '2 hours', window_close_at=now()-interval '1 minute' WHERE id=$1", f.CampaignID)
				require.NoError(t, err)
			},
		},
		{
			name: "assignment archived",
			mutate: func(t *testing.T, ctx context.Context, pool *pgxpool.Pool, f fixture, _ string) {
				_, err := pool.Exec(ctx, "UPDATE assignments SET active=FALSE WHERE id=$1", f.AssignmentID)
				require.NoError(t, err)
			},
		},
		{
			name: "assignment no longer ready",
			mutate: func(t *testing.T, ctx context.Context, pool *pgxpool.Pool, f fixture, _ string) {
				_, err := pool.Exec(ctx, "UPDATE assignments SET outcome='failed' WHERE id=$1", f.AssignmentID)
				require.NoError(t, err)
			},
		},
		{
			name: "superseded generation",
			mutate: func(t *testing.T, ctx context.Context, pool *pgxpool.Pool, f fixture, _ string) {
				_, err := pool.Exec(ctx, "UPDATE assignments SET generation=generation+1 WHERE id=$1", f.AssignmentID)
				require.NoError(t, err)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pool := testPool(t)
			ctx := t.Context()
			store := postgres.NewAccessStore(pool)
			f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
			_, err := pool.Exec(ctx, "UPDATE assignments SET outcome='ready' WHERE id=$1", f.AssignmentID)
			require.NoError(t, err)
			peerID := f.AssignmentID + "-peer"
			seedLease(t, ctx, pool, f, peerID, "100.64.0.2", 0, expiresAt)
			if tc.mutate != nil {
				tc.mutate(t, ctx, pool, f, peerID)
			}

			candidates, err := store.RecoveryCandidates(ctx, time.Now())
			require.NoError(t, err)
			lease, recoverable, err := store.RecoverableLease(ctx, peerID, time.Now())
			require.NoError(t, err)

			if !tc.want {
				require.NotContains(t, candidates, peerID)
				require.False(t, recoverable, "an ineligible lease must not be restored")
				return
			}
			require.Contains(t, candidates, peerID)
			require.True(t, recoverable, "a live lease must be restorable")
			// What recovery installs must be exactly what the grant installed:
			// a team recovers by reconnecting with the credential it holds, not
			// by downloading a new one.
			require.Equal(t, peerID, lease.PeerID)
			require.Equal(t, f.AssignmentID, lease.AssignmentID)
			require.Equal(t, 0, lease.Generation)
			require.Equal(t, "100.64.0.2", lease.TunnelIP)
			require.Equal(t, []string{"10.204.1.0/24"}, lease.DestinationCIDRs)
			require.True(t, expiresAt.Equal(lease.ExpiresAt), "expires_at must read back as granted, got %s", lease.ExpiresAt)
			require.Equal(t, coreaccess.LeaseGranted, lease.State)
			require.False(t, lease.GrantedAt.IsZero())
		})
	}
}

// A candidate that stops being eligible between the listing and the read is
// refused by the read: the list is a hint, never an authorization.
func TestRecoverableLeaseRefusesCandidateRevokedAfterListing(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	store := postgres.NewAccessStore(pool)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, "UPDATE assignments SET outcome='ready' WHERE id=$1", f.AssignmentID)
	require.NoError(t, err)
	peerID := f.AssignmentID + "-peer"
	seedLease(t, ctx, pool, f, peerID, "100.64.0.2", 0, time.Now().Add(time.Hour))

	candidates, err := store.RecoveryCandidates(ctx, time.Now())
	require.NoError(t, err)
	require.Contains(t, candidates, peerID)

	require.NoError(t, store.RevokePeer(ctx, peerID))
	_, recoverable, err := store.RecoverableLease(ctx, peerID, time.Now())
	require.NoError(t, err)
	require.False(t, recoverable)
}

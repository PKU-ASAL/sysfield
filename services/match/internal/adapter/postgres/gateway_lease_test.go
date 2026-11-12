package postgres_test

import (
	"context"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

func TestGatewayLeaseRetainsOriginalRouteAfterRevocation(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	store := postgres.NewAccessStore(pool)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, "UPDATE assignments SET outcome='ready' WHERE id=$1", f.AssignmentID)
	require.NoError(t, err)
	now := time.Now().UTC()
	original := coreaccess.AccessLease{AssignmentID: f.AssignmentID, PeerID: "peer-" + f.AssignmentID, GrantedAt: now, ExpiresAt: now.Add(time.Hour), DestinationCIDRs: []string{"10.204.1.0/24"}, Topology: "cf-" + f.AssignmentID, AgentID: "worker-02", GatewayID: "gw-02", GatewayURL: "http://worker-02:49881", GatewayEndpoint: "worker-02:49820"}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "UPDATE access_leases SET revoked_at=now(),deregistered_at=now() WHERE assignment_id=$1", f.AssignmentID)
	})
	_, err = store.ReserveLease(ctx, original)
	require.NoError(t, err)
	_, err = store.RevokeLease(ctx, f.AssignmentID)
	require.NoError(t, err)
	route, err := store.LeaseByPeer(ctx, original.PeerID)
	require.NoError(t, err)
	require.Equal(t, original.Topology, route.Topology)
	require.Equal(t, original.AgentID, route.AgentID)
	require.Equal(t, original.GatewayID, route.GatewayID)
	require.Equal(t, original.GatewayURL, route.GatewayURL)
	require.Equal(t, original.GatewayEndpoint, route.GatewayEndpoint)
	// A newer topology observation must not rewrite an old peer's receipt.
	require.NoError(t, store.SavePlacement(ctx, coreaccess.TopologyPlacement{Topology: original.Topology, AgentID: "worker-01", Protocol: "agent.v1", GatewayID: "gw-01", GatewayURL: "http://worker-01:49881", BoundAt: now, ObservedAt: now}))
	repeated, err := store.LeaseByPeer(ctx, original.PeerID)
	require.NoError(t, err)
	require.Equal(t, route, repeated)
	require.Error(t, store.SavePlacement(ctx, coreaccess.TopologyPlacement{Topology: original.Topology, AgentID: "worker-01", Protocol: "agent.v1", GatewayID: "gw-01", GatewayURL: "http://worker-01:49881", Generation: 1, BoundAt: now, ObservedAt: now}))
}

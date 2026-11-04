package postgres_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	appaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/access"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// blockingPlane answers deregistrations for a fixed set of peers only when their
// context ends, and records every peer it was asked about.
type blockingPlane struct {
	mu      sync.Mutex
	blocked map[string]bool
	asked   []string
}

func (d *blockingPlane) Info(context.Context) (string, string, error) { return "", "", nil }
func (d *blockingPlane) RegisterPeer(context.Context, coreaccess.PeerAccess) error {
	return nil
}
func (d *blockingPlane) DeregisterPeer(ctx context.Context, peer string) error {
	d.mu.Lock()
	d.asked = append(d.asked, peer)
	blocked := d.blocked[peer]
	d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		// A real data plane cannot answer on an expired budget either.
		return err
	}
	if !blocked {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}
func (d *blockingPlane) askedFor() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.asked...)
}

// seedPendingLeases writes n revoked-but-not-deregistered leases, oldest first,
// so the sweep's ORDER BY granted_at, peer_id is deterministic.
func seedPendingLeases(t *testing.T, ctx context.Context, pool *pgxpool.Pool, f fixture, n int) []string {
	t.Helper()
	peers := make([]string, 0, n)
	for i := 0; i < n; i++ {
		peer := fmt.Sprintf("%s-peer-%03d", f.AssignmentID, i)
		_, err := pool.Exec(ctx, `INSERT INTO access_leases(assignment_id,peer_id,granted_at,expires_at,revoked_at,tunnel_ip,generation,destination_cidrs)
			VALUES($1,$2,now()+($3::int * interval '1 second'),now()+interval '1 hour',now(),$4,0,$5)`,
			f.AssignmentID, peer, i, fmt.Sprintf("100.64.0.%d", 2+i), []string{"10.204.1.0/24"})
		require.NoError(t, err)
		peers = append(peers, peer)
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "UPDATE access_leases SET deregistered_at=now() WHERE assignment_id=$1", f.AssignmentID)
	})
	return peers
}

// TestRevocationSweepMakesProgressPastStuckItems is the scale question behind
// F09: the sweep retries pending deregistrations every round, bounded by a round
// budget, so a few items that always consume their slice must not leave every
// item behind them untried forever. Before this test existed the sweep restarted
// from the same head each round and the tail was never attempted at all.
func TestRevocationSweepMakesProgressPastStuckItems(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	store := postgres.NewAccessStore(pool)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	peers := seedPendingLeases(t, ctx, pool, f, 40)

	// The first two by the sweep's ordering never answer; everything else does.
	stuck := map[string]bool{peers[0]: true, peers[1]: true}
	plane := &blockingPlane{blocked: stuck}
	useCase := appaccess.New(nil, nil, nil, nil, store, plane, appaccess.ClockFunc(time.Now))

	// Two rounds, each with the budget cmd/sysfield-match gives a sweep. The stuck
	// items eat the first round's whole slice.
	for round := 0; round < 2; round++ {
		bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := useCase.ReconcileRevocations(bounded)
		cancel()
		require.Error(t, err, "round %d: the stuck peers must surface as an error", round)
	}

	asked := plane.askedFor()
	require.Contains(t, asked, peers[0], "the stuck head is retried")

	// The assertions are about progress, not about which peers were asked: once a
	// round's budget is gone the loop still walks the remaining items, and each
	// one fails instantly on the expired context. So "was it attempted" is true
	// even when the round accomplished nothing — what has to hold is that the
	// budget reaches work that can succeed.
	pending, err := store.PendingDeregistration(ctx)
	require.NoError(t, err)
	require.Less(t, len(pending), len(peers),
		"two bounded rounds left every pending lease unreleased (%d): the stuck items consumed both budgets", len(pending))
	require.Len(t, pending, len(stuck),
		"everything except the stuck items should have been released, got %d pending", len(pending))
}

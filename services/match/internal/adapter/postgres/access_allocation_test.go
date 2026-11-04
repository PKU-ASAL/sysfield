package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	appaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/access"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/migrations"
	"github.com/stretchr/testify/require"
	"sync"
	"testing"
	"time"
)

func TestAccessAddressesAreUniqueAndHeldUntilDeregistration(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	store := postgres.NewAccessStore(pool)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	_, readyErr := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, readyErr)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "UPDATE access_leases SET revoked_at=now(),deregistered_at=now() WHERE assignment_id=$1", f.AssignmentID)
	})
	lease := func(i int) coreaccess.AccessLease {
		return coreaccess.AccessLease{AssignmentID: f.AssignmentID, PeerID: fmt.Sprintf("%s-peer-%d", f.AssignmentID, i), GrantedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), DestinationCIDRs: []string{"10.204.1.0/24"}}
	}
	var wg sync.WaitGroup
	type outcome struct {
		lease coreaccess.AccessLease
		err   error
	}
	results := make(chan outcome, 32)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) { defer wg.Done(); l, e := store.ReserveLease(ctx, lease(i)); results <- outcome{l, e} }(i)
	}
	wg.Wait()
	close(results)
	seen := map[string]bool{}
	var first coreaccess.AccessLease
	for result := range results {
		require.NoError(t, result.err)
		require.False(t, seen[result.lease.TunnelIP])
		seen[result.lease.TunnelIP] = true
		first = result.lease
	}
	require.Len(t, seen, 32)
	require.NoError(t, store.RevokePeer(ctx, first.PeerID))
	next, err := store.ReserveLease(ctx, lease(32))
	require.NoError(t, err)
	require.NotEqual(t, first.TunnelIP, next.TunnelIP, "revoked-but-not-deregistered address is still owned")
	require.NoError(t, store.MarkDeregistered(ctx, []string{first.PeerID}))
	_, err = pool.Exec(ctx, "UPDATE access_leases SET tunnel_ip=$1 WHERE peer_id=$2", first.TunnelIP, next.PeerID)
	require.NoError(t, err, "confirmed deregistration releases the unique address slot")
}

func TestAccessMigrationRefusesUnconfirmedLegacyPeers(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	tx, err := pool.Begin(ctx)
	require.NoError(t, err)
	defer tx.Rollback(ctx)
	// A temporary table shadows the real table only for this transaction.
	_, err = tx.Exec(ctx, "CREATE TEMP TABLE access_leases(deregistered_at timestamptz) ON COMMIT DROP; INSERT INTO access_leases VALUES(NULL)")
	require.NoError(t, err)
	sql, err := migrations.FS.ReadFile("003_access_addresses.sql")
	require.NoError(t, err)
	_, err = tx.Exec(ctx, string(sql))
	require.ErrorContains(t, err, "revoke all legacy access leases")
}

func TestAccessAddressExhaustionIsExplicit(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	store := postgres.NewAccessStore(pool)
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	_, readyErr := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, readyErr)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), "UPDATE access_leases SET revoked_at=now(),deregistered_at=now() WHERE assignment_id=$1", f.AssignmentID)
	})
	for i := 0; i <= 253; i++ {
		_, err := store.ReserveLease(ctx, coreaccess.AccessLease{AssignmentID: f.AssignmentID, PeerID: fmt.Sprintf("%s-%d", f.AssignmentID, i), GrantedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), DestinationCIDRs: []string{"10.204.1.0/24"}})
		if errors.Is(err, appaccess.ErrAddressExhausted) {
			return
		}
		require.NoError(t, err)
	}
	t.Fatal("address pool never reported exhaustion")
}

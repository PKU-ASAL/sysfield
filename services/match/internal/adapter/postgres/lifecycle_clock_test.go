package postgres_test

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	appaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/provision"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestGrantWindowUsesTimeAfterLockWait(t *testing.T) {
	pool := testPool(t)
	for _, kind := range []string{"lease", "package"} {
		t.Run(kind, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
			_, err := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
			require.NoError(t, err)
			row, err := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, f.AssignmentID)
			require.NoError(t, err)
			blocker, err := pool.Begin(ctx)
			require.NoError(t, err)
			defer blocker.Rollback(context.Background())
			var pid int
			require.NoError(t, blocker.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid))
			if kind == "lease" {
				_, err = blocker.Exec(ctx, `SELECT pg_advisory_xact_lock(2026092901)`)
			} else {
				_, err = blocker.Exec(ctx, `SELECT id FROM campaigns WHERE id=$1 FOR UPDATE`, f.CampaignID)
			}
			require.NoError(t, err)
			done := make(chan error, 1)
			peerID := randomID(t, "peer")
			t.Cleanup(func() {
				_, _ = pool.Exec(context.Background(), `UPDATE access_leases SET revoked_at=now(),deregistered_at=now() WHERE peer_id=$1`, peerID)
			})
			go func() {
				if kind == "lease" {
					_, e := postgres.NewAccessStore(pool).ReserveLease(ctx, coreaccess.AccessLease{AssignmentID: f.AssignmentID, PeerID: peerID, GrantedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), DestinationCIDRs: []string{"10.204.1.0/24"}})
					done <- e
				} else {
					done <- postgres.NewPackageStore(pool, []byte("test")).SavePackage(ctx, f.AssignmentID, provision.Record{Version: row.Version, ExpiresAt: time.Now().Add(time.Hour)})
				}
			}()
			ticker := time.NewTicker(time.Millisecond)
			defer ticker.Stop()
			for {
				var waiting bool
				require.NoError(t, pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))`, pid).Scan(&waiting))
				if waiting {
					break
				}
				select {
				case <-ticker.C:
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			}
			// The waiting transaction has already started. This close time is newer
			// than transaction_timestamp(), but older than the eventual guarded write.
			_, err = blocker.Exec(ctx, `UPDATE campaigns SET window_open_at=clock_timestamp()-interval '1 hour',window_close_at=clock_timestamp() WHERE id=$1`, f.CampaignID)
			require.NoError(t, err)
			require.NoError(t, blocker.Commit(ctx))
			err = <-done
			if kind == "lease" {
				require.ErrorIs(t, err, appaccess.ErrNotReady)
			} else {
				require.ErrorIs(t, err, provision.ErrNotPrepared)
			}
		})
	}
}

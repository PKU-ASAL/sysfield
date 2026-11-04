package postgres_test

import (
	"context"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/provision"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	coreaccess "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/access"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// Hold the campaign row before starting each write. A lock timeout is proof
// that the write participates in the archive serialization boundary, not just
// that a final SQL predicate happens to observe an already-archived fixture.
func TestLifecycleWritersWaitForCampaignLock(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	for _, kind := range []string{"subnet", "ready", "reset", "lease", "package"} {
		t.Run(kind, func(t *testing.T) {
			f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
			assignments := postgres.NewAssignmentRepository(pool)
			row, err := assignments.GetAssignment(ctx, f.AssignmentID)
			require.NoError(t, err)
			if kind == "lease" || kind == "package" {
				_, err = pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
				require.NoError(t, err)
			}
			blocker, err := pool.Begin(ctx)
			require.NoError(t, err)
			defer blocker.Rollback(context.Background())
			_, err = blocker.Exec(ctx, `SELECT id FROM campaigns WHERE id=$1 FOR UPDATE`, f.CampaignID)
			require.NoError(t, err)
			bounded, cancel := context.WithTimeout(ctx, 150*time.Millisecond)
			defer cancel()
			switch kind {
			case "subnet":
				_, err = assignments.ReserveSubnet(bounded, f.AssignmentID, 0)
			case "ready":
				_, err = assignments.CommitReady(bounded, f.AssignmentID, row.Version, reconcile.NewReadyEvent(f.AssignmentID, time.Now(), "converging"))
			case "reset":
				_, err = assignments.CommitReset(bounded, f.AssignmentID, row.Version, 1, time.Now().Add(time.Hour))
			case "lease":
				_, err = postgres.NewAccessStore(pool).ReserveLease(bounded, coreaccess.AccessLease{AssignmentID: f.AssignmentID, PeerID: randomID(t, "peer"), GrantedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), DestinationCIDRs: []string{"10.204.1.0/24"}})
			case "package":
				err = postgres.NewPackageStore(pool, []byte("test")).SavePackage(bounded, f.AssignmentID, provision.Record{Version: row.Version, ExpiresAt: time.Now().Add(time.Hour)})
			}
			require.Error(t, err)
			require.ErrorIs(t, bounded.Err(), context.DeadlineExceeded)
		})
	}
}

func TestIntentRevisionsSurviveRapidReactivation(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	store := postgres.NewAssignmentRepository(pool)
	second := randomID(t, "asg")
	_, err := pool.Exec(ctx, `INSERT INTO assignments(id,campaign_id,team_id,revision_id,topology_name,inputs_digest,ready_deadline_at,active) VALUES($1,$2,$3,$4,$5,'digest',now(),false)`, second, f.CampaignID, f.TeamID, f.RevisionID, randomID(t, "cf"))
	require.NoError(t, err)
	seedMatch(t, ctx, pool, second, f.CampaignID, f.TeamID)
	_, err = store.ActivateAssignment(ctx, f.CampaignID, f.TeamID, second)
	require.NoError(t, err)
	suspended, err := store.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.EqualValues(t, 2, suspended.Assignment.SuspendRevision)
	_, err = store.ActivateAssignment(ctx, f.CampaignID, f.TeamID, f.AssignmentID)
	require.NoError(t, err)
	active, err := store.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.EqualValues(t, 3, active.Assignment.IntentRevision)
	require.Equal(t, suspended.Assignment.SuspendRevision, active.Assignment.SuspendRevision)
	records, err := store.LoadActive(ctx)
	require.NoError(t, err)
	require.Equal(t, active.Assignment.IntentRevision, findRecord(t, records, f.AssignmentID).Assignment.IntentRevision)
}

func TestArchiveAtomicallyInvalidatesGrantsAndIntent(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	_, err := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
	require.NoError(t, err)
	assignments := postgres.NewAssignmentRepository(pool)
	row, err := assignments.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	access := postgres.NewAccessStore(pool)
	lease, err := access.ReserveLease(ctx, coreaccess.AccessLease{AssignmentID: f.AssignmentID, PeerID: randomID(t, "peer"), GrantedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), DestinationCIDRs: []string{"10.204.1.0/24"}})
	require.NoError(t, err)
	t.Cleanup(func() {
		_, _ = pool.Exec(context.Background(), `UPDATE access_leases SET revoked_at=now(),deregistered_at=now() WHERE peer_id=$1`, lease.PeerID)
	})
	packages := postgres.NewPackageStore(pool, []byte("test"))
	require.NoError(t, packages.SavePackage(ctx, f.AssignmentID, provision.Record{Version: row.Version, ExpiresAt: time.Now().Add(time.Hour)}))
	campaigns := postgres.NewCampaignRepository(pool)
	_, version, err := campaigns.GetCampaign(ctx, f.CampaignID)
	require.NoError(t, err)
	ok, err := campaigns.UpdateCampaignState(ctx, f.CampaignID, campaign.StateArchived, version)
	require.NoError(t, err)
	require.True(t, ok)
	var revoked, released bool
	require.NoError(t, pool.QueryRow(ctx, `SELECT revoked_at IS NOT NULL,deregistered_at IS NOT NULL FROM access_leases WHERE peer_id=$1`, lease.PeerID).Scan(&revoked, &released))
	require.True(t, revoked)
	require.False(t, released)
	_, err = packages.ReadPackage(ctx, f.AssignmentID)
	require.ErrorIs(t, err, provision.ErrNotPrepared)
	after, err := assignments.GetAssignment(ctx, f.AssignmentID)
	require.NoError(t, err)
	require.Equal(t, row.Assignment.IntentRevision+1, after.Assignment.IntentRevision)
}

func TestGrantWritesRequireCurrentReadyAssignment(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	for _, condition := range []string{"not-ready", "suspend-pending", "expired-window", "inactive"} {
		t.Run(condition, func(t *testing.T) {
			f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
			_, err := pool.Exec(ctx, `UPDATE assignments SET outcome='ready' WHERE id=$1`, f.AssignmentID)
			require.NoError(t, err)
			switch condition {
			case "not-ready":
				_, err = pool.Exec(ctx, `UPDATE assignments SET outcome=NULL WHERE id=$1`, f.AssignmentID)
			case "suspend-pending":
				_, err = pool.Exec(ctx, `UPDATE assignments SET suspend_pending=true WHERE id=$1`, f.AssignmentID)
			case "inactive":
				_, err = pool.Exec(ctx, `UPDATE assignments SET active=false WHERE id=$1`, f.AssignmentID)
			case "expired-window":
				_, err = pool.Exec(ctx, `UPDATE campaigns SET window_open_at=now()-interval '2 hours',window_close_at=now()-interval '1 hour' WHERE id=$1`, f.CampaignID)
			}
			require.NoError(t, err)
			row, err := postgres.NewAssignmentRepository(pool).GetAssignment(ctx, f.AssignmentID)
			require.NoError(t, err)
			_, err = postgres.NewAccessStore(pool).ReserveLease(ctx, coreaccess.AccessLease{AssignmentID: f.AssignmentID, PeerID: randomID(t, "peer"), GrantedAt: time.Now(), ExpiresAt: time.Now().Add(time.Hour), DestinationCIDRs: []string{"10.204.1.0/24"}})
			require.Error(t, err)
			err = postgres.NewPackageStore(pool, []byte("test")).SavePackage(ctx, f.AssignmentID, provision.Record{Version: row.Version, ExpiresAt: time.Now().Add(time.Hour)})
			require.ErrorIs(t, err, provision.ErrNotPrepared)
		})
	}
}

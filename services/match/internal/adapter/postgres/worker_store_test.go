package postgres_test

import (
	"strings"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/workerregistry"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/require"
)

var (
	masterOne = []byte(strings.Repeat("m", 40))
	masterTwo = []byte(strings.Repeat("n", 40))
)

func workerEntry(name, host string, state workerregistry.State) workerregistry.Entry {
	return workerregistry.Entry{Name: name, State: state, RuntimeURL: "http://" + host + ":39876", RuntimeToken: "sysbox-token-" + name, GatewayID: "gateway-" + name,
		GatewayURL: "http://" + host + ":39881", GatewayToken: strings.Repeat("g", 40) + name, ObservationURL: "http://" + host + ":39883",
		ObservationToken: strings.Repeat("o", 40) + name, InventoryURL: "http://" + host + ":39892/network-subnets"}
}

// freshWorkers returns a store over an empty registry. The migration forbids deleting a worker, so tests that need
// a known registry truncate the table, which row triggers do not see; the database is disposable.
func freshWorkers(t *testing.T) (*postgres.WorkerStore, *pgxpool.Pool) {
	t.Helper()
	pool := testPool(t)
	_, err := pool.Exec(t.Context(), `TRUNCATE workers`)
	require.NoError(t, err)
	store, err := postgres.NewWorkerStore(pool, masterOne)
	require.NoError(t, err)
	return store, pool
}

func TestTokensAreStoredEncryptedAndReadBackExactly(t *testing.T) {
	store, pool := freshWorkers(t)
	e := workerEntry("worker-a", "10.0.0.2", workerregistry.Active)
	require.NoError(t, store.Insert(t.Context(), e, "admin:1"))
	var blob []byte
	require.NoError(t, pool.QueryRow(t.Context(), `SELECT secrets FROM workers WHERE name='worker-a'`).Scan(&blob))
	for _, secret := range []string{e.RuntimeToken, e.GatewayToken, e.ObservationToken} {
		require.NotContains(t, string(blob), secret, "a token must not be readable from the database")
	}
	snap, err := store.Snapshot(t.Context())
	require.NoError(t, err)
	require.Len(t, snap.Entries, 1)
	got := snap.Entries[0]
	require.Equal(t, []string{e.RuntimeToken, e.GatewayToken, e.ObservationToken}, []string{got.RuntimeToken, got.GatewayToken, got.ObservationToken})
	require.Equal(t, workerregistry.Active, got.State)
}

func TestAnotherMasterKeyCannotOpenTheTokensAndSaysSo(t *testing.T) {
	store, pool := freshWorkers(t)
	require.NoError(t, store.Insert(t.Context(), workerEntry("worker-a", "10.0.0.2", workerregistry.Active), "admin:1"))
	other, err := postgres.NewWorkerStore(pool, masterTwo)
	require.NoError(t, err)
	_, err = other.Snapshot(t.Context())
	require.ErrorIs(t, err, postgres.ErrWorkerSecrets)
}

func TestATokenBlobCannotBeMovedToAnotherWorker(t *testing.T) {
	store, pool := freshWorkers(t)
	require.NoError(t, store.Insert(t.Context(), workerEntry("worker-a", "10.0.0.2", workerregistry.Active), "admin:1"))
	require.NoError(t, store.Insert(t.Context(), workerEntry("worker-b", "10.0.0.3", workerregistry.Active), "admin:1"))
	_, err := pool.Exec(t.Context(), `UPDATE workers SET secrets=(SELECT secrets FROM workers WHERE name='worker-a') WHERE name='worker-b'`)
	require.NoError(t, err)
	_, err = store.Snapshot(t.Context())
	require.ErrorIs(t, err, postgres.ErrWorkerSecrets, "the worker name is bound into the ciphertext")
}

func TestEveryChangeMovesTheEpochAndSnapshotsAgreeWithIt(t *testing.T) {
	store, _ := freshWorkers(t)
	ctx := t.Context()
	start, err := store.Epoch(ctx)
	require.NoError(t, err)
	require.NoError(t, store.Insert(ctx, workerEntry("worker-a", "10.0.0.2", workerregistry.Active), "admin:1"))
	afterInsert, _ := store.Epoch(ctx)
	require.Greater(t, afterInsert, start)
	require.NoError(t, store.SetCapacity(ctx, "worker-a", 3, "limit", "admin:1"))
	require.NoError(t, store.SetState(ctx, "worker-a", workerregistry.Cordoned, "maintenance", "admin:1", 0))
	snap, err := store.Snapshot(ctx)
	require.NoError(t, err)
	now, _ := store.Epoch(ctx)
	require.Equal(t, now, snap.Epoch)
	require.Greater(t, snap.Epoch, afterInsert)
	require.Equal(t, 3, snap.Entries[0].Capacity)
	require.Equal(t, workerregistry.Cordoned, snap.Entries[0].State)
	require.Equal(t, "maintenance", snap.Entries[0].Reason)
}

func TestTheStateMachineIsEnforcedWithReasonsActorsAndVersions(t *testing.T) {
	store, pool := freshWorkers(t)
	ctx := t.Context()
	require.NoError(t, store.Insert(ctx, workerEntry("worker-a", "10.0.0.2", workerregistry.Pending), "admin:1"))
	require.ErrorIs(t, store.SetState(ctx, "worker-a", workerregistry.Cordoned, "x", "admin:1", 0), postgres.ErrWorkerTransition, "pending cannot be cordoned")
	require.NoError(t, store.SetState(ctx, "worker-a", workerregistry.Active, "backfilled", "admin:1", 0))
	require.Error(t, store.SetState(ctx, "worker-a", workerregistry.Cordoned, "", "admin:1", 0), "a reason is required")
	require.Error(t, store.SetState(ctx, "worker-a", workerregistry.Cordoned, "why", "", 0), "an actor is required")
	require.ErrorIs(t, store.SetState(ctx, "worker-a", workerregistry.Cordoned, "why", "admin:1", 1), postgres.ErrWorkerVersion, "stale view")
	require.NoError(t, store.SetState(ctx, "worker-a", workerregistry.Cordoned, "why", "admin:1", 2))
	require.ErrorIs(t, store.SetState(ctx, "worker-z", workerregistry.Active, "why", "admin:1", 0), postgres.ErrWorkerNotFound)
	require.ErrorIs(t, store.SetState(ctx, "worker-a", workerregistry.Retired, "why", "admin:1", 0), postgres.ErrWorkerTransition, "retirement has its own checks and is not available here")

	// The database itself refuses what the application should never attempt.
	_, err := pool.Exec(ctx, `DELETE FROM workers WHERE name='worker-a'`)
	require.ErrorContains(t, err, "never deleted")
	_, err = pool.Exec(ctx, `UPDATE workers SET name='worker-q' WHERE name='worker-a'`)
	require.ErrorContains(t, err, "renamed")
	_, err = pool.Exec(ctx, `UPDATE workers SET state='retired' WHERE name='worker-a'`)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `UPDATE workers SET state='active' WHERE name='worker-a'`)
	require.ErrorContains(t, err, "final", "a retired worker never comes back")
	require.ErrorIs(t, store.SetCapacity(ctx, "worker-a", 2, "why", "admin:1"), postgres.ErrWorkerNotFound, "a retired worker is not edited")
}

func TestDuplicatesAndInvalidEntriesAreRefused(t *testing.T) {
	store, _ := freshWorkers(t)
	ctx := t.Context()
	require.NoError(t, store.Insert(ctx, workerEntry("worker-a", "10.0.0.2", workerregistry.Active), "admin:1"))
	require.ErrorIs(t, store.Insert(ctx, workerEntry("worker-a", "10.0.0.9", workerregistry.Active), "admin:1"), postgres.ErrWorkerExists)
	require.ErrorIs(t, store.Insert(ctx, workerEntry("worker-b", "10.0.0.2", workerregistry.Active), "admin:1"), postgres.ErrWorkerExists, "one sysbox url, one worker")
	bad := workerEntry("bad name", "10.0.0.5", workerregistry.Active)
	require.Error(t, store.Insert(ctx, bad, "admin:1"))
	require.ErrorIs(t, store.Insert(ctx, workerEntry("worker-c", "10.0.0.6", workerregistry.Cordoned), "admin:1"), postgres.ErrWorkerTransition, "a worker is registered pending or active")
	require.Error(t, store.Insert(ctx, workerEntry("worker-d", "10.0.0.7", workerregistry.Active), ""))
}

func TestImportFillsAnEmptyRegistryOnceAndNeverMerges(t *testing.T) {
	store, _ := freshWorkers(t)
	ctx := t.Context()
	entries := []workerregistry.Entry{workerEntry("worker-a", "10.0.0.2", workerregistry.Active), workerEntry("worker-b", "10.0.0.3", workerregistry.Cordoned)}
	require.NoError(t, store.ImportAll(ctx, entries, "admin:1"))
	snap, err := store.Snapshot(ctx)
	require.NoError(t, err)
	require.Len(t, snap.Entries, 2)
	require.ErrorIs(t, store.ImportAll(ctx, entries[:1], "admin:1"), postgres.ErrWorkerRegistryOld)
	// A failure part-way leaves nothing behind.
	fresh, _ := freshWorkers(t)
	broken := []workerregistry.Entry{workerEntry("worker-a", "10.0.0.2", workerregistry.Active), workerEntry("worker-b", "10.0.0.2", workerregistry.Active)}
	require.Error(t, fresh.ImportAll(ctx, broken, "admin:1"))
	snap, err = fresh.Snapshot(ctx)
	require.NoError(t, err)
	require.Empty(t, snap.Entries)
}

func TestOnlyRevisionsOfCampaignsThatCanStillCreateEnvironmentsAreNeeded(t *testing.T) {
	store, pool := freshWorkers(t)
	ctx := t.Context()
	has := func(rev string) bool {
		list, err := store.NeededRevisions(ctx)
		require.NoError(t, err)
		for _, r := range list {
			if r.ID == rev {
				require.Equal(t, "bundle_ref", r.RuntimeRef, "the runtime revision the worker must return")
				return true
			}
		}
		return false
	}
	for state, want := range map[string]bool{"draft": true, "committed": true, "open": true, "closed": false, "archived": false, "discarded": false} {
		f := seedFixture(t, ctx, pool, campaign.State(state), time.Now().Add(time.Hour))
		require.Equal(t, want, has(f.RevisionID), state)
	}
	f := seedFixture(t, ctx, pool, campaign.StateOpen, time.Now().Add(time.Hour))
	require.True(t, has(f.RevisionID))
	_, err := pool.Exec(ctx, `UPDATE campaign_scenarios SET retired_at=now() WHERE campaign_id=$1`, f.CampaignID)
	require.NoError(t, err)
	require.False(t, has(f.RevisionID), "a scenario retired from its campaign no longer needs to be on a new worker")
}

func TestAWorkersBlackboxAddressIsStoredWithoutBeingASecretAndOlderRowsHaveNone(t *testing.T) {
	store, pool := freshWorkers(t)
	ctx := t.Context()
	withSLA := workerEntry("worker-a", "10.0.0.2", workerregistry.Active)
	withSLA.BlackboxURL = "http://10.0.0.2:9115"
	require.NoError(t, store.Insert(ctx, withSLA, "admin:1"))
	require.NoError(t, store.Insert(ctx, workerEntry("worker-b", "10.0.0.3", workerregistry.Active), "admin:1"))
	snap, err := store.Snapshot(ctx)
	require.NoError(t, err)
	got := map[string]string{}
	for _, e := range snap.Entries {
		got[e.Name] = e.BlackboxURL
	}
	require.Equal(t, map[string]string{"worker-a": "http://10.0.0.2:9115", "worker-b": ""}, got)
	var column *string
	require.NoError(t, pool.QueryRow(ctx, `SELECT blackbox_url FROM workers WHERE name='worker-b'`).Scan(&column))
	require.Nil(t, column, "no SLA is NULL, not an empty string")
	var blob []byte
	require.NoError(t, pool.QueryRow(ctx, `SELECT secrets FROM workers WHERE name='worker-a'`).Scan(&blob))
	require.NotContains(t, string(blob), "9115", "the address is not part of the encrypted secrets")
}

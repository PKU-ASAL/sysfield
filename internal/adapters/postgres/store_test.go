package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/adapters/postgres/migrations"
	"github.com/pku-asal/cyberfield/internal/adapters/secret"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	testdb "github.com/pku-asal/cyberfield/internal/testkit/postgres"
	"github.com/stretchr/testify/require"
)

func testStore(t *testing.T) *Store {
	return testStoreWithOptions(t)
}

func testStoreWithOptions(t *testing.T, options ...Option) *Store {
	t.Helper()
	dsn := os.Getenv("CYBERFIELD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CYBERFIELD_TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	dsn = testdb.IsolatedDSN(t, dsn)
	store, err := Open(context.Background(), dsn, options...)
	require.NoError(t, err)
	t.Cleanup(store.Close)
	return store
}

func TestPrepareSandboxesAllocatesDistinctNetworksAcrossRevisionsConcurrently(t *testing.T) {
	store := testStoreWithOptions(t, WithNetworkConfig(NetworkConfig{AddressSpace: netip.MustParsePrefix("10.200.0.0/22"), SubnetBits: 24, Cooldown: 10 * time.Minute}))
	ctx := context.Background()
	revisions := make([]scenario.ScenarioRevision, 2)
	boxes := make([]sandbox.Sandbox, 2)
	for i := range revisions {
		var err error
		revisions[i], err = scenario.NewScenarioRevision(fmt.Sprintf("concurrent-%d", i), "sysbox", "topology.hcl", []byte("topology"))
		require.NoError(t, err)
		require.NoError(t, store.SaveRevision(ctx, revisions[i]))
		boxes[i], err = sandbox.NewSandbox(fmt.Sprintf("concurrent-%d-001", i), revisions[i].ID, "sysbox")
		require.NoError(t, err)
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range boxes {
		wg.Add(1)
		go func(i int) { defer wg.Done(); errs[i] = store.PrepareSandboxes(ctx, []sandbox.Sandbox{boxes[i]}) }(i)
	}
	wg.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	first, err := store.GetNetworkLease(ctx, boxes[0].ID(), 1)
	require.NoError(t, err)
	second, err := store.GetNetworkLease(ctx, boxes[1].ID(), 1)
	require.NoError(t, err)
	require.NotEqual(t, first.Snapshot().SubnetCIDR, second.Snapshot().SubnetCIDR)
}

func TestProviderMutationLockSerializesIndependentStores(t *testing.T) {
	first := testStore(t)
	secondPool, err := pgxpool.New(context.Background(), first.Pool().Config().ConnString())
	require.NoError(t, err)
	t.Cleanup(secondPool.Close)
	second := &Store{pool: secondPool, networkConfig: first.networkConfig}

	firstEntered := make(chan struct{})
	releaseFirst := make(chan struct{})
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- first.WithProviderMutationLock(context.Background(), "lock-box", func(context.Context) error {
			close(firstEntered)
			<-releaseFirst
			return nil
		})
	}()
	<-firstEntered

	secondEntered := false
	waitCtx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	err = second.WithProviderMutationLock(waitCtx, "lock-box", func(context.Context) error {
		secondEntered = true
		return nil
	})
	cancel()
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.False(t, secondEntered)

	close(releaseFirst)
	require.NoError(t, <-firstDone)
	require.NoError(t, second.WithProviderMutationLock(context.Background(), "lock-box", func(context.Context) error {
		secondEntered = true
		return nil
	}))
	require.True(t, secondEntered)
}

func TestProviderMutationLockDoesNotStarveSingleConnectionDataPool(t *testing.T) {
	base := testStore(t)
	config := base.Pool().Config().Copy()
	config.MaxConns = 1
	config.MinConns = 0
	dataPool, err := pgxpool.NewWithConfig(context.Background(), config)
	require.NoError(t, err)
	t.Cleanup(dataPool.Close)
	store := &Store{pool: dataPool, networkConfig: base.networkConfig}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err = store.WithProviderMutationLock(ctx, "single-connection-box", func(lockCtx context.Context) error {
		var value int
		return store.Pool().QueryRow(lockCtx, `SELECT 1`).Scan(&value)
	})

	require.NoError(t, err)
}

func TestRequestDestroyAtomicallyCancelsPendingSandbox(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("cancel-pending", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("cancel-pending-box", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(ctx, []sandbox.Sandbox{box}))

	cancelled, err := store.RequestDestroy(ctx, box.ID(), false)

	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxDestroyed, cancelled.State())
	lease, err := store.GetNetworkLease(ctx, box.ID(), 1)
	require.NoError(t, err)
	require.Equal(t, sandbox.NetworkLeaseCooling, lease.Snapshot().State)
	var failedAt *time.Time
	var failure *string
	err = store.Pool().QueryRow(ctx, `SELECT failed_at,error FROM job_intents WHERE job_key=$1`, "provision:"+box.ID()+":1").Scan(&failedAt, &failure)
	require.NoError(t, err)
	require.NotNil(t, failedAt)
	require.NotNil(t, failure)
	var destroyIntentCount int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key LIKE $1`, "destroy:"+box.ID()+":%").Scan(&destroyIntentCount))
	require.Zero(t, destroyIntentCount)
	eventCount, err := store.CountDomainEventsForTest(ctx, box.ID(), sandbox.EventSandboxDestroyed)
	require.NoError(t, err)
	require.Equal(t, 1, eventCount)
}

func TestRetryDestroyRetainsOriginalProvisionLeaseGeneration(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("retry-destroy-lease", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("retry-destroy-lease-box", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(ctx, []sandbox.Sandbox{box}))
	handle, err := sandbox.NewProviderHandle(json.RawMessage(`{"topology":"cf-retry-destroy-lease-box-g1"}`))
	require.NoError(t, err)
	require.NoError(t, box.BeginProvision(sandbox.ProviderOperation{
		ExternalID: "provision:cf-retry-destroy-lease-box-g1", InstanceKey: "cf-retry-destroy-lease-box-g1", Status: sandbox.OperationSucceeded, Handle: handle,
	}))
	require.NoError(t, store.UpdateSandbox(ctx, box, 0))

	firstDestroy, err := store.RequestDestroy(ctx, box.ID(), false)
	require.NoError(t, err)
	require.Equal(t, int64(2), firstDestroy.Generation())
	expected := firstDestroy.Version()
	require.NoError(t, firstDestroy.MarkProviderRun(sandbox.ProviderOperation{
		ExternalID: "destroy:cf-retry-destroy-lease-box-g1:g2", InstanceKey: "cf-retry-destroy-lease-box-g1", Status: sandbox.OperationFailed, Handle: handle, Error: "provider cleanup failed",
	}))
	require.NoError(t, store.UpdateSandbox(ctx, firstDestroy, expected))
	expected = firstDestroy.Version()
	require.NoError(t, firstDestroy.MarkDestroyFailed(firstDestroy.Generation(), "provider cleanup failed"))
	require.NoError(t, store.UpdateSandbox(ctx, firstDestroy, expected))

	retried, err := store.RequestDestroy(ctx, box.ID(), true)
	require.NoError(t, err)
	require.Equal(t, int64(3), retried.Generation())
	require.Empty(t, retried.ProviderOperation().ExternalID)
	var providerOperationIsNull bool
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT provider_operation IS NULL FROM sandboxes WHERE id=$1`, box.ID()).Scan(&providerOperationIsNull))
	require.True(t, providerOperationIsNull)
	var raw []byte
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT payload FROM job_intents WHERE job_key=$1`, "destroy:"+box.ID()+":3").Scan(&raw))
	var job sandbox.DestroyJob
	require.NoError(t, json.Unmarshal(raw, &job))
	require.Equal(t, int64(1), job.LeaseGeneration)
}

func TestPrepareSandboxesRetryReturnsOriginalNetwork(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("retry-network", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("retry-network-001", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(ctx, []sandbox.Sandbox{box}))
	first, err := store.GetNetworkLease(ctx, box.ID(), 1)
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(ctx, []sandbox.Sandbox{box}))
	second, err := store.GetNetworkLease(ctx, box.ID(), 1)
	require.NoError(t, err)
	require.Equal(t, first.Snapshot(), second.Snapshot())
}

func TestPrepareSandboxesSkipsCoolingAndReusesExpiredNetworks(t *testing.T) {
	store := testStoreWithOptions(t, WithNetworkConfig(NetworkConfig{AddressSpace: netip.MustParsePrefix("10.201.0.0/23"), SubnetBits: 24, Cooldown: 10 * time.Minute}))
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("cooling-network", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	first, _ := sandbox.NewSandbox("cooling-001", revision.ID, "sysbox")
	second, _ := sandbox.NewSandbox("cooling-002", revision.ID, "sysbox")
	require.NoError(t, store.PrepareSandboxes(ctx, []sandbox.Sandbox{first}))
	firstLease, err := store.GetNetworkLease(ctx, first.ID(), 1)
	require.NoError(t, err)
	_, err = store.ReleaseNetworkLease(ctx, first.ID(), 1, time.Now().UTC(), 10*time.Minute)
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(ctx, []sandbox.Sandbox{second}))
	secondLease, err := store.GetNetworkLease(ctx, second.ID(), 1)
	require.NoError(t, err)
	require.NotEqual(t, firstLease.Snapshot().SubnetCIDR, secondLease.Snapshot().SubnetCIDR)

	third, _ := sandbox.NewSandbox("cooling-003", revision.ID, "sysbox")
	_, err = store.pool.Exec(ctx, `UPDATE network_leases
		SET created_at=now()-interval '20 minutes', released_at=now()-interval '15 minutes', reusable_at=now()-interval '5 minutes'
		WHERE sandbox_id=$1`, first.ID())
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(ctx, []sandbox.Sandbox{third}))
	thirdLease, err := store.GetNetworkLease(ctx, third.ID(), 1)
	require.NoError(t, err)
	require.Equal(t, firstLease.Snapshot().SubnetCIDR, thirdLease.Snapshot().SubnetCIDR)
}

func TestPrepareSandboxesCapacityFailureIsAtomic(t *testing.T) {
	store := testStoreWithOptions(t, WithNetworkConfig(NetworkConfig{AddressSpace: netip.MustParsePrefix("10.202.0.0/23"), SubnetBits: 24, Cooldown: 10 * time.Minute}))
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("capacity-network", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	boxes := make([]sandbox.Sandbox, 3)
	for i := range boxes {
		boxes[i], _ = sandbox.NewSandbox(fmt.Sprintf("capacity-%03d", i+1), revision.ID, "sysbox")
	}
	require.ErrorIs(t, store.PrepareSandboxes(ctx, boxes), sandbox.ErrNetworkCapacity)
	for _, box := range boxes {
		_, err := store.GetSandbox(ctx, box.ID())
		require.ErrorIs(t, err, sandbox.ErrNotFound)
	}
}

func TestRegisterLegacyNetworkLeasesPreservesOldMappingAndFailsOnCollision(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("legacy-network", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	// The real startup path claims this marker during Open. Reset it here to
	// exercise the first-run backfill and its collision behavior directly.
	_, err = store.pool.Exec(ctx, `DROP TABLE IF EXISTS network_lease_backfills`)
	require.NoError(t, err)
	first, _ := sandbox.NewSandbox("legacy-network-revision-001", revision.ID, "sysbox")
	second, _ := sandbox.NewSandbox("legacy-network-revision-002", revision.ID, "sysbox")
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{first, second}))
	require.NoError(t, store.RegisterLegacyNetworkLeases(ctx))
	digest := sha256.Sum256([]byte("legacy-network-revision"))
	base := uint32(digest[0])<<8 | uint32(digest[1])
	for i, box := range []sandbox.Sandbox{first, second} {
		lease, err := store.GetNetworkLease(ctx, box.ID(), 1)
		require.NoError(t, err)
		index := (base + uint32(i+1)) & 0xffff
		require.Equal(t, fmt.Sprintf("10.%d.%d.0/24", index>>8, index&0xff), lease.Snapshot().SubnetCIDR.String())
	}

	left, right := oldHashCollision()
	leftBox, _ := sandbox.NewSandbox(left+"-001", revision.ID, "sysbox")
	rightBox, _ := sandbox.NewSandbox(right+"-001", revision.ID, "sysbox")
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{leftBox, rightBox}))
	_, err = store.pool.Exec(ctx, `DROP TABLE IF EXISTS network_lease_backfills`)
	require.NoError(t, err)
	require.Error(t, store.RegisterLegacyNetworkLeases(ctx), "legacy CIDR collisions must fail instead of moving a live network")
}

func TestLegacyBackfillMarkerPreventsRestartReRegistrationAfterExpiredLease(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("restart-network", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, _ := sandbox.NewSandbox("restart-network-001", revision.ID, "sysbox")
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	_, err = store.pool.Exec(ctx, `DROP TABLE IF EXISTS network_lease_backfills`)
	require.NoError(t, err)
	require.NoError(t, store.RegisterLegacyNetworkLeases(ctx))
	_, err = store.pool.Exec(ctx, `DELETE FROM network_leases WHERE sandbox_id=$1`, box.ID())
	require.NoError(t, err)
	// A later startup sees the durable marker and must not reinterpret this
	// intentionally removed lease as an un-migrated legacy network.
	require.NoError(t, store.RegisterLegacyNetworkLeases(ctx))
	_, err = store.GetNetworkLease(ctx, box.ID(), 1)
	require.ErrorIs(t, err, sandbox.ErrNotFound)
}

func oldHashCollision() (string, string) {
	seen := make(map[[2]byte]string)
	for i := 0; ; i++ {
		identity := fmt.Sprintf("collision-%d", i)
		digest := sha256.Sum256([]byte(identity))
		key := [2]byte{digest[0], digest[1]}
		if previous := seen[key]; previous != "" {
			return previous, identity
		}
		seen[key] = identity
	}
}

func TestRevisionRoundTrip(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", []byte("network topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))

	got, err := store.GetRevision(context.Background(), revision.ID)
	require.NoError(t, err)
	require.Equal(t, revision.ID, got.ID)
	require.WithinDuration(t, revision.CreatedAt, got.CreatedAt, time.Microsecond)
	require.Equal(t, time.UTC, got.CreatedAt.Location())
	require.Equal(t, revision.Content(), got.Content())

	byDigest, err := store.FindRevisionByDigest(context.Background(), revision.ScenarioID, revision.Digest)
	require.NoError(t, err)
	require.Equal(t, revision.ID, byDigest.ID)
}

func TestBundleRevisionRoundTrip(t *testing.T) {
	store := testStore(t)
	content := []byte("bundle topology")
	bundle := scenario.BundleDescriptor{Digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Ref: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Size: 123, ManifestVersion: 1}
	revision, err := scenario.RehydrateScenarioRevision(scenario.ScenarioRevisionSnapshot{ID: "campus-bundle-" + bundle.Digest[:12], ScenarioID: "campus-bundle", Provider: "sysbox", Source: "topology.hcl", Digest: bundle.Digest, Content: content, Bundle: &bundle, CreatedAt: time.Now().UTC()})
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	got, err := store.GetRevision(context.Background(), revision.ID)
	require.NoError(t, err)
	require.Equal(t, bundle, *got.Bundle)
}

func TestGeneratedValueEnsureAndRetireRoundTrip(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("values", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := sandbox.NewSandbox("box-values", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{box}))
	candidate := initialization.GeneratedValueInstance{ID: "value-a", SandboxID: box.ID(), Generation: 1, DefinitionKey: "proof", Purpose: "canary", SecretRef: "ref-a", Digest: strings.Repeat("a", 64), DefinitionDigest: strings.Repeat("b", 64), State: initialization.GeneratedValueActive, CreatedAt: time.Now().UTC()}
	first, created, err := store.EnsureGeneratedValue(context.Background(), candidate)
	require.NoError(t, err)
	require.True(t, created)
	other := candidate
	other.ID = "value-b"
	other.SecretRef = "ref-b"
	winner, created, err := store.EnsureGeneratedValue(context.Background(), other)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, first.ID, winner.ID)
	retired, err := store.RetireGeneratedValue(context.Background(), first.ID)
	require.NoError(t, err)
	require.Equal(t, initialization.GeneratedValueRetired, retired.State)
	metadata, err := store.ListGeneratedValueMetadata(context.Background(), box.ID(), 1)
	require.NoError(t, err)
	require.Len(t, metadata, 1)
	require.Equal(t, first.ID, metadata[0].ID)
	require.Equal(t, candidate.DefinitionKey, metadata[0].DefinitionKey)
	require.Equal(t, candidate.Digest, metadata[0].Digest)
}

func TestSandboxLifecycleMigrationAllowsInitializationStates(t *testing.T) {
	sql := migrations.SandboxInitializationLifecycle
	require.Contains(t, sql, "DROP CONSTRAINT IF EXISTS sandboxes_state_check")
	require.Contains(t, sql, "'initializing'")
	require.Contains(t, sql, "'verifying'")
	require.Contains(t, sql, "'quarantined'")
	require.Contains(t, sql, "'verified'")
	require.Contains(t, sql, "generated_value_instances_state_check")
}

func TestSandboxLifecycleMigrationAcceptsInitializationStatesInPostgres(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("lifecycle", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := sandbox.NewSandbox("box-lifecycle", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{box}))
	for _, state := range []string{"initializing", "verifying"} {
		_, err = store.Pool().Exec(context.Background(), `UPDATE sandboxes SET state=$1 WHERE id=$2`, state, box.ID())
		require.NoError(t, err)
	}
	_, err = store.Pool().Exec(context.Background(), `UPDATE sandboxes SET state='invalid' WHERE id=$1`, box.ID())
	require.Error(t, err)
}

func TestGeneratedValueClaimsLegacyNullDefinitionDigestOnce(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("legacy-values", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := sandbox.NewSandbox("box-legacy-values", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{box}))
	_, err = store.Pool().Exec(context.Background(), `INSERT INTO generated_value_instances(id,sandbox_id,generation,definition_key,purpose,secret_ref,digest,definition_digest,state,created_at) VALUES('legacy',$1,1,'proof','canary','ref',repeat('a',64),NULL,'active',now())`, box.ID())
	require.NoError(t, err)
	candidate := initialization.GeneratedValueInstance{ID: "candidate", SandboxID: box.ID(), Generation: 1, DefinitionKey: "proof", Purpose: "canary", SecretRef: "candidate-ref", Digest: strings.Repeat("b", 64), DefinitionDigest: strings.Repeat("c", 64), State: initialization.GeneratedValueActive, CreatedAt: time.Now().UTC()}
	winner, created, err := store.EnsureGeneratedValue(context.Background(), candidate)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, candidate.DefinitionDigest, winner.DefinitionDigest)
	drift := candidate
	drift.DefinitionDigest = strings.Repeat("d", 64)
	_, _, err = store.EnsureGeneratedValue(context.Background(), drift)
	require.ErrorIs(t, err, sandbox.ErrConflict)
}

func TestInitializationRoundTripUsesOptimisticVersion(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("initialization", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := sandbox.NewSandbox("box-initialization", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{box}))
	now := time.Now().UTC()
	initial := initialization.Initialization{ID: "init-1", SandboxID: box.ID(), Generation: 1, RevisionID: revision.ID, BundleDigest: strings.Repeat("a", 64), State: "pending", Version: 0, CreatedAt: now, UpdatedAt: now}
	require.NoError(t, store.SaveInitialization(context.Background(), initial))
	got, err := store.GetInitialization(context.Background(), box.ID(), 1)
	require.NoError(t, err)
	require.Equal(t, initial.ID, got.ID)
	stale := got
	got.State = "running"
	got.Version = 1
	got.UpdatedAt = now.Add(time.Second)
	require.NoError(t, store.UpdateInitialization(context.Background(), got, 0))
	require.ErrorIs(t, store.UpdateInitialization(context.Background(), stale, 0), sandbox.ErrConflict)
	for _, mutate := range []func(*initialization.Initialization){func(v *initialization.Initialization) { v.ID = "other" }, func(v *initialization.Initialization) { v.RevisionID = "other" }, func(v *initialization.Initialization) { v.BundleDigest = strings.Repeat("b", 64) }} {
		bad := got
		bad.Version = 2
		mutate(&bad)
		require.ErrorIs(t, store.UpdateInitialization(context.Background(), bad, 1), sandbox.ErrConflict)
	}
}

func TestCompleteInitializationRequiresEveryExpectedActiveValue(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("complete", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := sandbox.NewSandbox("box-complete", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, box.MarkProvisioning())
	handle, err := sandbox.NewProviderHandle(json.RawMessage(`{"topology":"box-complete"}`))
	require.NoError(t, err)
	require.NoError(t, box.MarkProviderRun(sandbox.ProviderOperation{ExternalID: "op-complete", InstanceKey: "box-complete", Status: sandbox.OperationSucceeded, Handle: handle}))
	require.NoError(t, box.MarkInitializing(sandbox.HealthObservation{Status: sandbox.HealthHealthy}, 1))
	require.NoError(t, box.MarkVerifying(1))
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{box}))
	initializationRecord, err := initialization.NewInitialization("init-complete", box.ID(), 1, revision.ID, revision.Digest)
	require.NoError(t, err)
	require.NoError(t, initializationRecord.MarkRunning(1))
	require.NoError(t, initializationRecord.MarkVerifying(1))
	require.NoError(t, store.SaveInitialization(context.Background(), initializationRecord))
	value := initialization.GeneratedValueInstance{ID: "value-complete", SandboxID: box.ID(), Generation: 1, DefinitionKey: "proof", Purpose: "canary", SecretRef: "secret", Digest: strings.Repeat("a", 64), DefinitionDigest: strings.Repeat("b", 64), State: initialization.GeneratedValueActive, CreatedAt: time.Now().UTC()}
	_, _, err = store.EnsureGeneratedValue(context.Background(), value)
	require.NoError(t, err)
	expectedInitialization, expectedSandbox := initializationRecord.Version, box.Version()
	require.NoError(t, initializationRecord.MarkVerified(1))
	require.NoError(t, box.MarkReady(sandbox.HealthObservation{Status: sandbox.HealthHealthy}, 1))
	payload := []byte(`{"generation":1}`)
	require.ErrorIs(t, store.CompleteInitialization(context.Background(), initializationRecord, expectedInitialization, box, expectedSandbox, []string{"missing"}, sandbox.EventSandboxReady, payload), sandbox.ErrConflict)
	unchanged, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxVerifying, unchanged.State())
	metadata, err := store.ListGeneratedValueMetadata(context.Background(), box.ID(), 1)
	require.NoError(t, err)
	require.Equal(t, initialization.GeneratedValueActive, metadata[0].State)
	require.NoError(t, store.CompleteInitialization(context.Background(), initializationRecord, expectedInitialization, box, expectedSandbox, []string{"proof"}, sandbox.EventSandboxReady, payload))
	ready, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxReady, ready.State())
	metadata, err = store.ListGeneratedValueMetadata(context.Background(), box.ID(), 1)
	require.NoError(t, err)
	require.Equal(t, initialization.GeneratedValueVerified, metadata[0].State)
}

func TestHandoffInitializationAtomicallyMovesBothStatesAndCreatesIntent(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("handoff", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := sandbox.NewSandbox("box-handoff", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, box.MarkProvisioning())
	handle, err := sandbox.NewProviderHandle(json.RawMessage(`{"topology":"box-handoff"}`))
	require.NoError(t, err)
	require.NoError(t, box.MarkProviderRun(sandbox.ProviderOperation{ExternalID: "op-handoff", InstanceKey: "box-handoff", Status: sandbox.OperationSucceeded, Handle: handle}))
	require.NoError(t, box.MarkInitializing(sandbox.HealthObservation{Status: sandbox.HealthHealthy}, 1))
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{box}))
	initializationRecord, err := initialization.NewInitialization("init-handoff", box.ID(), 1, revision.ID, revision.Digest)
	require.NoError(t, err)
	require.NoError(t, initializationRecord.MarkRunning(1))
	require.NoError(t, store.SaveInitialization(context.Background(), initializationRecord))
	expectedInitialization, expectedSandbox := initializationRecord.Version, box.Version()
	require.NoError(t, initializationRecord.MarkVerifying(1))
	require.NoError(t, box.MarkVerifying(1))
	jobPayload := []byte(`{"sandbox_id":"box-handoff","generation":1}`)
	intent := sandbox.JobIntent{Key: "verify:box-handoff:1", Type: "verify_sandbox", Payload: jobPayload}
	payload := []byte(`{"generation":1}`)
	require.ErrorIs(t, store.HandoffInitialization(context.Background(), initializationRecord, expectedInitialization+1, box, expectedSandbox, sandbox.EventSandboxVerifying, payload, intent), sandbox.ErrConflict)
	unchanged, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxInitializing, unchanged.State())
	require.NoError(t, store.HandoffInitialization(context.Background(), initializationRecord, expectedInitialization, box, expectedSandbox, sandbox.EventSandboxVerifying, payload, intent))
	verifying, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxVerifying, verifying.State())
	storedInitialization, err := store.GetInitialization(context.Background(), box.ID(), 1)
	require.NoError(t, err)
	require.Equal(t, initialization.InitializationVerifying, storedInitialization.State)
	var intents int
	require.NoError(t, store.Pool().QueryRow(context.Background(), `SELECT count(*) FROM job_intents WHERE job_key=$1`, intent.Key).Scan(&intents))
	require.Equal(t, 1, intents)
}

func TestInitializationIntegrityMigrationBackfillsBundleDigestBeforeNotNull(t *testing.T) {
	sql := migrations.InitializationIntegrity
	add := strings.Index(sql, "ADD COLUMN bundle_digest text,")
	backfill := strings.Index(sql, "UPDATE initializations")
	notNull := strings.Index(sql, "ALTER COLUMN bundle_digest SET NOT NULL")
	require.GreaterOrEqual(t, add, 0)
	require.Greater(t, backfill, add)
	require.Greater(t, notNull, backfill)
	require.Contains(t, sql, "COALESCE(revision.bundle_digest, revision.digest)")
}

func TestCreateSandboxesIsAtomicAndListsByID(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", []byte("network topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	a, err := sandbox.NewSandbox("box-b", revision.ID, "sysbox")
	require.NoError(t, err)
	b, err := sandbox.NewSandbox("box-a", revision.ID, "sysbox")
	require.NoError(t, err)

	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{a, b}))
	got, err := store.ListSandboxes(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{"box-a", "box-b"}, []string{got[0].ID(), got[1].ID()})

	c, err := sandbox.NewSandbox("box-c", revision.ID, "sysbox")
	require.NoError(t, err)
	require.ErrorIs(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{c, a}), sandbox.ErrAlreadyExists)
	_, err = store.GetSandbox(context.Background(), c.ID())
	require.ErrorIs(t, err, sandbox.ErrNotFound)
}

func TestUpdateSandboxUsesOptimisticVersion(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", []byte("network topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := sandbox.NewSandbox("box-a", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{box}))
	stale := box
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, store.UpdateSandbox(context.Background(), box, 0))
	require.ErrorIs(t, store.UpdateSandbox(context.Background(), stale, 0), sandbox.ErrConflict)
}

func TestUpdateSandboxRejectsNonSequentialVersion(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", []byte("network topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := sandbox.NewSandbox("box-a", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{box}))
	require.ErrorIs(t, store.UpdateSandbox(context.Background(), box, 0), sandbox.ErrConflict)
}

func TestSandboxRoundTripPreservesOpaqueProviderJSONDefensively(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", []byte("network topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := sandbox.NewSandbox("box-a", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, box.MarkProvisioning())
	raw := json.RawMessage(`{"workspace":{"id":"opaque-1"},"run":"run-1"}`)
	handle, err := sandbox.NewProviderHandle(raw)
	require.NoError(t, err)
	require.NoError(t, box.MarkProviderRun(sandbox.ProviderOperation{ExternalID: "run-1", Status: sandbox.OperationRunning, Handle: handle}))
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{box}))
	raw[0] = 'X'

	got, err := store.GetSandbox(context.Background(), box.ID())
	require.NoError(t, err)
	require.JSONEq(t, `{"workspace":{"id":"opaque-1"},"run":"run-1"}`, string(got.ProviderHandle().RawMessage()))
	returned := got.ProviderHandle().RawMessage()
	returned[0] = 'X'
	require.True(t, got.ProviderHandle().Valid())
}

func TestProviderInstanceKeyIsUniqueWithinProvider(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", []byte("network topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))

	first := sandboxWithInstanceKey(t, "box-a", revision.ID, "sysbox", "workspace-1")
	duplicate := sandboxWithInstanceKey(t, "box-b", revision.ID, "sysbox", "workspace-1")
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{first}))
	require.ErrorIs(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{duplicate}), sandbox.ErrAlreadyExists)

	otherProviderRevision, err := scenario.NewScenarioRevision("campus-easy-k8s", "kubernetes", "manifests.yaml", []byte("k8s topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), otherProviderRevision))
	otherProvider := sandboxWithInstanceKey(t, "box-c", otherProviderRevision.ID, "kubernetes", "workspace-1")
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{otherProvider}))

	got, err := store.GetSandbox(context.Background(), first.ID())
	require.NoError(t, err)
	require.Equal(t, "workspace-1", got.ProviderInstanceKey())
}

func TestProviderInstanceKeyConstraintAppliesOnUpdateAndAllowsNulls(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", []byte("network topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	first, err := sandbox.NewSandbox("box-a", revision.ID, "sysbox")
	require.NoError(t, err)
	second, err := sandbox.NewSandbox("box-b", revision.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{first, second}))

	for _, box := range []*sandbox.Sandbox{&first, &second} {
		require.NoError(t, box.MarkProvisioning())
		require.NoError(t, store.UpdateSandbox(context.Background(), *box, 0))
	}
	firstOperation := providerOperationWithInstanceKey(t, "run-a", "workspace-1")
	require.NoError(t, first.MarkProviderRun(firstOperation))
	require.NoError(t, store.UpdateSandbox(context.Background(), first, 1))
	secondOperation := providerOperationWithInstanceKey(t, "run-b", "workspace-1")
	require.NoError(t, second.MarkProviderRun(secondOperation))
	require.ErrorIs(t, store.UpdateSandbox(context.Background(), second, 1), sandbox.ErrAlreadyExists)

	persisted, err := store.GetSandbox(context.Background(), second.ID())
	require.NoError(t, err)
	require.Empty(t, persisted.ProviderInstanceKey())
	require.Equal(t, sandbox.SandboxProvisioning, persisted.State())
}

func TestProviderOperationExternalIDIsScopedByProvider(t *testing.T) {
	store := testStore(t)
	sysboxRevision, err := scenario.NewScenarioRevision("sysbox-scenario", "sysbox", "topology.hcl", []byte("sysbox"))
	require.NoError(t, err)
	k8sRevision, err := scenario.NewScenarioRevision("k8s-scenario", "kubernetes", "manifest.yaml", []byte("k8s"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), sysboxRevision))
	require.NoError(t, store.SaveRevision(context.Background(), k8sRevision))
	a := sandboxWithOperation(t, "box-a", sysboxRevision.ID, "sysbox", "shared-run")
	b := sandboxWithOperation(t, "box-b", k8sRevision.ID, "kubernetes", "shared-run")
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{a, b}))
	sameProvider := sandboxWithOperation(t, "box-c", sysboxRevision.ID, "sysbox", "shared-run")
	require.ErrorIs(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{sameProvider}), sandbox.ErrAlreadyExists)
}

func TestJobIntentsCanBeClaimedAndAcknowledged(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, _ := sandbox.NewSandbox("box-a", revision.ID, "sysbox")
	require.NoError(t, store.PrepareSandboxes(context.Background(), []sandbox.Sandbox{box}))

	claimed, err := store.ClaimJobIntents(context.Background(), 10, time.Minute)
	require.NoError(t, err)
	require.Len(t, claimed, 1)
	require.Equal(t, "provision:box-a:1", claimed[0].Key)
	require.NotEmpty(t, claimed[0].ClaimToken)
	again, err := store.ClaimJobIntents(context.Background(), 10, time.Minute)
	require.NoError(t, err)
	require.Empty(t, again)
	require.NoError(t, store.MarkJobIntentDispatched(context.Background(), claimed[0].Key, claimed[0].ClaimToken))
	require.ErrorIs(t, store.MarkJobIntentDispatched(context.Background(), claimed[0].Key, claimed[0].ClaimToken), sandbox.ErrConflict)
}

func TestJobIntentConcurrentClaimersReceiveDisjointWork(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	for _, id := range []string{"box-a", "box-b"} {
		box, newErr := sandbox.NewSandbox(id, revision.ID, revision.Provider)
		require.NoError(t, newErr)
		require.NoError(t, store.PrepareSandboxes(context.Background(), []sandbox.Sandbox{box}))
	}

	start := make(chan struct{})
	results := make(chan []sandbox.JobIntent, 2)
	errs := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			claimed, claimErr := store.ClaimJobIntents(context.Background(), 1, time.Minute)
			results <- claimed
			errs <- claimErr
		}()
	}
	close(start)
	first, second := <-results, <-results
	require.NoError(t, <-errs)
	require.NoError(t, <-errs)
	require.Len(t, first, 1)
	require.Len(t, second, 1)
	require.NotEqual(t, first[0].Key, second[0].Key)
}

func TestExpiredJobIntentClaimCannotBeAcknowledgedByOldOwner(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := sandbox.NewSandbox("box-a", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(context.Background(), []sandbox.Sandbox{box}))

	oldClaim, err := store.ClaimJobIntents(context.Background(), 1, time.Millisecond)
	require.NoError(t, err)
	require.Len(t, oldClaim, 1)
	require.Eventually(t, func() bool {
		newClaim, claimErr := store.ClaimJobIntents(context.Background(), 1, time.Minute)
		if claimErr != nil || len(newClaim) != 1 {
			return false
		}
		require.NotEqual(t, oldClaim[0].ClaimToken, newClaim[0].ClaimToken)
		require.ErrorIs(t, store.MarkJobIntentDispatched(context.Background(), oldClaim[0].Key, oldClaim[0].ClaimToken), sandbox.ErrConflict)
		require.NoError(t, store.MarkJobIntentDispatched(context.Background(), newClaim[0].Key, newClaim[0].ClaimToken))
		return true
	}, time.Second, 5*time.Millisecond)
}

func TestSandboxProviderMustMatchRevisionProvider(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	box, err := sandbox.NewSandbox("box-a", revision.ID, "kubernetes")
	require.NoError(t, err)
	require.Error(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{box}))
}

func TestPrepareSandboxesAtomicallyCreatesEventsAndJobIntents(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	a, _ := sandbox.NewSandbox("box-a", revision.ID, "sysbox")
	b, _ := sandbox.NewSandbox("box-b", revision.ID, "sysbox")
	require.NoError(t, store.PrepareSandboxes(context.Background(), []sandbox.Sandbox{a, b}))
	var events, intents int
	require.NoError(t, store.pool.QueryRow(context.Background(), `SELECT count(*) FROM domain_events`).Scan(&events))
	require.NoError(t, store.pool.QueryRow(context.Background(), `SELECT count(*) FROM job_intents`).Scan(&intents))
	require.Equal(t, 2, events)
	require.Equal(t, 2, intents)

	c, _ := sandbox.NewSandbox("box-c", revision.ID, "sysbox")
	require.ErrorIs(t, store.PrepareSandboxes(context.Background(), []sandbox.Sandbox{c, a}), sandbox.ErrAlreadyExists)
	require.ErrorIs(t, func() error { _, err := store.GetSandbox(context.Background(), c.ID()); return err }(), sandbox.ErrNotFound)
	require.NoError(t, store.pool.QueryRow(context.Background(), `SELECT count(*) FROM job_intents`).Scan(&intents))
	require.Equal(t, 2, intents)
}

func TestNetworkLeaseMigrationDefinesIdentityAndCIDRUniqueness(t *testing.T) {
	sql := migrations.NetworkLeases
	require.Contains(t, sql, "PRIMARY KEY (sandbox_id, generation)")
	require.Contains(t, sql, "UNIQUE (provider, address_space, subnet_cidr)")
	require.Contains(t, sql, "ON DELETE RESTRICT")
	require.Contains(t, sql, "state IN ('active','cooling')")
}

func TestNetworkLeaseRoundTripRejectsDuplicateCIDRAndReleasesToCooling(t *testing.T) {
	store := testStore(t)
	revision, err := scenario.NewScenarioRevision("network", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	first, _ := sandbox.NewSandbox("network-a", revision.ID, revision.Provider)
	second, _ := sandbox.NewSandbox("network-b", revision.ID, revision.Provider)
	require.NoError(t, store.CreateSandboxes(context.Background(), []sandbox.Sandbox{first, second}))

	createdAt := time.Date(2026, 8, 15, 10, 0, 0, 123000000, time.UTC)
	_, err = store.Pool().Exec(context.Background(), `INSERT INTO network_leases
		(sandbox_id,generation,provider,address_space,subnet_cidr,state,created_at)
		VALUES($1,1,'sysbox','10.0.0.0/8','10.23.41.0/24','active',$2)`, first.ID(), createdAt)
	require.NoError(t, err)

	lease, err := store.GetNetworkLease(context.Background(), first.ID(), 1)
	require.NoError(t, err)
	require.Equal(t, "10.23.41.0/24", lease.Snapshot().SubnetCIDR.String())
	require.WithinDuration(t, createdAt, lease.Snapshot().CreatedAt, time.Microsecond)

	_, err = store.Pool().Exec(context.Background(), `INSERT INTO network_leases
		(sandbox_id,generation,provider,address_space,subnet_cidr,state,created_at)
		VALUES($1,1,'sysbox','10.0.0.0/8','10.23.41.0/24','active',$2)`, second.ID(), createdAt)
	require.Error(t, err)

	releasedAt := createdAt.Add(time.Hour)
	cooldown := 10 * time.Minute
	released, err := store.ReleaseNetworkLease(context.Background(), first.ID(), 1, releasedAt, cooldown)
	require.NoError(t, err)
	require.Equal(t, sandbox.NetworkLeaseCooling, released.Snapshot().State)
	require.Equal(t, releasedAt, *released.Snapshot().ReleasedAt)
	require.Equal(t, releasedAt.Add(cooldown), *released.Snapshot().ReusableAt)
	_, err = store.Pool().Exec(context.Background(), `INSERT INTO network_leases
		(sandbox_id,generation,provider,address_space,subnet_cidr,state,created_at)
		VALUES($1,1,'sysbox','10.0.0.0/8','10.23.41.0/24','active',$2)`, second.ID(), releasedAt)
	require.Error(t, err, "a cooling CIDR must remain reserved")

	idempotent, err := store.ReleaseNetworkLease(context.Background(), first.ID(), 1, releasedAt.Add(time.Hour), time.Hour)
	require.NoError(t, err)
	require.Equal(t, released.Snapshot(), idempotent.Snapshot())
}

func TestReleaseNetworkLeaseRejectsNonPositiveCooldown(t *testing.T) {
	store := testStore(t)
	_, err := store.ReleaseNetworkLease(context.Background(), "missing", 1, time.Now().UTC(), 0)
	require.ErrorIs(t, err, sandbox.ErrConflict)
}

func TestAccessLeaseRoundTripReadsInetAsAddress(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("access-round-trip", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("access-round-trip-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))

	lease, err := access.NewAccessLease(
		"al-round-trip",
		box.ID(),
		"client-public-key",
		"client-key-fingerprint",
		box.Generation(),
		netip.MustParseAddr("10.250.0.109"),
		netip.MustParsePrefix("10.23.41.0/24"),
		time.Now().UTC().Add(time.Hour),
	)
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))

	got, err := store.GetAccessLease(ctx, lease.ID())
	require.NoError(t, err)
	require.Equal(t, netip.MustParseAddr("10.250.0.109"), got.ClientAddress())
}

func TestAccessLeasesRejectDuplicateLiveClientAddress(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("access-address", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("access-address-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))

	newLease := func(id, publicKey string) access.AccessLease {
		lease, leaseErr := access.NewAccessLease(id, box.ID(), publicKey, id+"-fingerprint", box.Generation(), netip.MustParseAddr("10.250.0.42"), netip.MustParsePrefix("10.23.41.0/24"), time.Now().UTC().Add(time.Hour))
		require.NoError(t, leaseErr)
		require.NoError(t, lease.BeginConfigure())
		return lease
	}
	first := newLease("al-address-a", "public-key-a")
	require.NoError(t, store.CreateAccessLease(ctx, first))
	require.ErrorIs(t, store.CreateAccessLease(ctx, newLease("al-address-b", "public-key-b")), sandbox.ErrAlreadyExists)

	require.NoError(t, first.BeginRevoke())
	require.NoError(t, store.UpdateAccessLease(ctx, first, first.Version()-1))
	require.NoError(t, first.Revoke())
	require.NoError(t, store.UpdateAccessLease(ctx, first, first.Version()-1))
	require.NoError(t, store.CreateAccessLease(ctx, newLease("al-address-c", "public-key-c")))
}

func TestCreateAccessLeaseWithIntentIsAtomic(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("access-intent", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("access-intent-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-intent", box.ID(), "public-key-intent", "fingerprint-intent", box.Generation(), netip.MustParseAddr("10.250.0.43"), netip.MustParsePrefix("10.23.42.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	job := access.AccessJob{LeaseID: lease.ID(), SandboxID: box.ID(), Generation: box.Generation()}

	require.NoError(t, store.CreateAccessLeaseWithIntent(ctx, lease, job))
	count, err := store.CountJobIntentsForTest(ctx)
	require.NoError(t, err)
	require.Equal(t, 1, count)

	duplicate := lease
	duplicateSnapshot := duplicate.Snapshot()
	duplicateSnapshot.ID = "al-intent-duplicate"
	duplicateSnapshot.ClientPublicKey = "public-key-intent-duplicate"
	duplicateSnapshot.KeyFingerprint = "fingerprint-intent-duplicate"
	duplicate, err = access.RehydrateAccessLease(duplicateSnapshot)
	require.NoError(t, err)
	require.ErrorIs(t, store.CreateAccessLeaseWithIntent(ctx, duplicate, job), sandbox.ErrAlreadyExists)
	_, err = store.GetAccessLease(ctx, duplicate.ID())
	require.ErrorIs(t, err, sandbox.ErrNotFound)
}

func TestCreateAccessLeaseProfileWithIntentCommitsAllThreeRecordsAtomically(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("access-profile-intent", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("access-profile-intent-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	newRequest := func(id, address string) access.AccessLeaseProfileRequest {
		lease, leaseErr := access.NewAccessLease(id, box.ID(), "public-"+id, "fingerprint-"+id, box.Generation(), netip.MustParseAddr(address), netip.MustParsePrefix("10.23.45.0/24"), time.Now().UTC().Add(time.Hour))
		require.NoError(t, leaseErr)
		require.NoError(t, lease.BeginConfigure())
		return access.AccessLeaseProfileRequest{
			Lease:   lease,
			Job:     access.AccessJob{LeaseID: lease.ID(), SandboxID: lease.SandboxID(), Generation: lease.SandboxGeneration()},
			Profile: access.AccessProfileMetadata{TokenHash: strings.Repeat("d", 64), SecretRef: id + ".secret", ExpiresAt: lease.ExpiresAt()},
		}
	}

	first := newRequest("al-profile-atomic", "10.250.0.47")
	require.NoError(t, store.CreateAccessLeaseProfileWithIntent(ctx, first))
	recovered, profile, available, err := store.GetAccessLeaseProfile(ctx, first.Lease.ID())
	require.NoError(t, err)
	require.True(t, available)
	require.Equal(t, first.Lease.ID(), recovered.ID())
	require.Equal(t, first.Profile.TokenHash, profile.TokenHash)
	require.Equal(t, first.Profile.SecretRef, profile.SecretRef)
	var intents int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_apply:"+first.Lease.ID()).Scan(&intents))
	require.Equal(t, 1, intents)

	second := newRequest("al-profile-rollback", "10.250.0.48")
	require.ErrorIs(t, store.CreateAccessLeaseProfileWithIntent(ctx, second), sandbox.ErrAlreadyExists)
	_, err = store.GetAccessLease(ctx, second.Lease.ID())
	require.ErrorIs(t, err, sandbox.ErrNotFound)
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_apply:"+second.Lease.ID()).Scan(&intents))
	require.Zero(t, intents)
}

func TestRequestAccessLeaseRevokeTransitionsAndRepairsIntentAtomically(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("access-revoke-intent", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("access-revoke-intent-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-revoke-intent", box.ID(), "public-key-revoke", "fingerprint-revoke", box.Generation(), netip.MustParseAddr("10.250.0.46"), netip.MustParsePrefix("10.23.44.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	require.NoError(t, lease.Activate("operation-revoke"))
	require.NoError(t, store.CreateAccessLease(ctx, lease))

	revoking, err := store.RequestAccessLeaseRevoke(ctx, lease.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoking, revoking.State())
	var intents int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+lease.ID()).Scan(&intents))
	require.Equal(t, 1, intents)

	_, err = store.Pool().Exec(ctx, `DELETE FROM job_intents WHERE job_key=$1`, "access_revoke:"+lease.ID())
	require.NoError(t, err)
	repaired, err := store.RequestAccessLeaseRevoke(ctx, lease.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoking, repaired.State())
	require.Equal(t, revoking.Version(), repaired.Version())
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+lease.ID()).Scan(&intents))
	require.Equal(t, 1, intents)

	require.NoError(t, repaired.Revoke())
	require.NoError(t, store.UpdateAccessLease(ctx, repaired, repaired.Version()-1))
	_, err = store.Pool().Exec(ctx, `DELETE FROM job_intents WHERE job_key=$1`, "access_revoke:"+lease.ID())
	require.NoError(t, err)
	revoked, err := store.RequestAccessLeaseRevoke(ctx, lease.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoked, revoked.State())
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+lease.ID()).Scan(&intents))
	require.Equal(t, 1, intents)
}

func TestRequestAccessLeaseRevokeRedispatchesFailedAttempt(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("access-revoke-retry", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("access-revoke-retry-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-revoke-retry", box.ID(), "public-key-retry", "fingerprint-retry", box.Generation(), netip.MustParseAddr("10.250.0.49"), netip.MustParsePrefix("10.23.46.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	require.NoError(t, lease.Activate("operation-retry"))
	require.NoError(t, store.CreateAccessLease(ctx, lease))

	revoking, err := store.RequestAccessLeaseRevoke(ctx, lease.ID())
	require.NoError(t, err)
	_, err = store.Pool().Exec(ctx, `UPDATE job_intents SET dispatched_at=now() WHERE job_key=$1`, "access_revoke:"+lease.ID())
	require.NoError(t, err)
	require.NoError(t, revoking.Fail())
	require.NoError(t, store.UpdateAccessLease(ctx, revoking, revoking.Version()-1))

	retried, err := store.RequestAccessLeaseRevoke(ctx, lease.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoking, retried.State())
	var dispatchedAt *time.Time
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT dispatched_at FROM job_intents WHERE job_key=$1`, "access_revoke:"+lease.ID()).Scan(&dispatchedAt))
	require.Nil(t, dispatchedAt, "retry must make the durable intent dispatchable again")
}

func TestPutAccessRevokeIntentRedispatchesCompletedIntent(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	const leaseID = "lease-stale-compensation"
	require.NoError(t, store.PutAccessRevokeIntent(ctx, leaseID))
	_, err := store.Pool().Exec(ctx, `UPDATE job_intents SET dispatched_at=now() WHERE job_key=$1`, "access_revoke:"+leaseID)
	require.NoError(t, err)

	require.NoError(t, store.PutAccessRevokeIntent(ctx, leaseID))

	var dispatchedAt *time.Time
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT dispatched_at FROM job_intents WHERE job_key=$1`, "access_revoke:"+leaseID).Scan(&dispatchedAt))
	require.Nil(t, dispatchedAt)
}

func TestPromoteConnectionWithLeaseRevokeIsAtomic(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("connection-promotion", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("connection-promotion-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	hash := sha256.Sum256([]byte("promotion-team-token"))
	require.NoError(t, store.CreateTeam(ctx, competition.Team{ID: "promotion-team", Name: "Promotion Team", TokenHash: hash[:]}))
	require.NoError(t, store.CreateChallenge(ctx, competition.Challenge{ID: "promotion-challenge", Name: "Promotion Challenge", RevisionID: revision.ID}))
	require.NoError(t, store.CreateAssignment(ctx, competition.Assignment{ID: "promotion-assignment", TeamID: "promotion-team", ChallengeID: "promotion-challenge", SandboxID: box.ID()}))
	assignment, err := store.GetAssignment(ctx, "promotion-assignment")
	require.NoError(t, err)
	newActiveLease := func(id, publicKey string, address netip.Addr) access.AccessLease {
		created, createErr := access.NewAccessLease(id, box.ID(), publicKey, id+"-fingerprint", box.Generation(), address, netip.MustParsePrefix("10.23.45.0/24"), time.Now().UTC().Add(time.Hour))
		require.NoError(t, createErr)
		require.NoError(t, created.BeginConfigure())
		require.NoError(t, created.Activate("operation-"+id))
		require.NoError(t, store.CreateAccessLease(ctx, created))
		return created
	}
	oldLease := newActiveLease("al-promotion-old", "public-promotion-old", netip.MustParseAddr("10.250.0.47"))
	newLease := newActiveLease("al-promotion-new", "public-promotion-new", netip.MustParseAddr("10.250.0.48"))
	connection, err := access.NewConnection("conn-promotion", assignment.ID, assignment.SandboxID, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, connection.BeginRotation(newLease.ID(), newLease.ExpiresAt()))
	require.NoError(t, store.CreateConnection(ctx, connection))
	expected := connection.Version
	oldID, err := connection.PromotePending()
	require.NoError(t, err)
	require.Equal(t, oldLease.ID(), oldID)

	require.ErrorIs(t, store.PromoteConnectionWithLeaseRevoke(ctx, connection, expected-1, oldID), sandbox.ErrConflict)
	unchanged, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, access.ConnectionRotating, unchanged.State)
	oldUnchanged, err := store.GetAccessLease(ctx, oldID)
	require.NoError(t, err)
	require.Equal(t, access.AccessActive, oldUnchanged.State())
	var intents int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+oldID).Scan(&intents))
	require.Zero(t, intents)

	require.NoError(t, store.PromoteConnectionWithLeaseRevoke(ctx, connection, expected, oldID))
	got, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, access.ConnectionActive, got.State)
	require.Equal(t, newLease.ID(), got.CurrentLeaseID)
	oldGot, err := store.GetAccessLease(ctx, oldID)
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoking, oldGot.State())
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+oldID).Scan(&intents))
	require.Equal(t, 1, intents)
}

func TestCreateConnectionAccessOwnsLeaseProfileAndIntentAtomically(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	assignment, box := competitionAssignmentFixture(t, store, "atomic-create")
	lease := configuringAccessLease(t, "al-atomic-create", box, "10.250.0.61")
	connection, err := access.NewConnection("conn-atomic-create", assignment.ID, assignment.SandboxID, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	request := connectionAccessRequestFixture(connection, lease, access.ConnectionOperation{Type: access.ConnectionOperationCreate, AssignmentID: assignment.ID, ConnectionID: connection.ID, LeaseID: lease.ID(), IdempotencyKeyHash: strings.Repeat("a", 64)})

	require.NoError(t, store.CreateConnectionAccess(ctx, request))
	got, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, lease.ID(), got.PendingLeaseID)
	_, err = store.GetAccessLease(ctx, lease.ID())
	require.NoError(t, err)
	var intents, profiles int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_apply:"+lease.ID()).Scan(&intents))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profiles WHERE lease_id=$1`, lease.ID()).Scan(&profiles))
	require.Equal(t, 1, intents)
	require.Equal(t, 1, profiles)
	_, err = store.Pool().Exec(ctx, `INSERT INTO access_profiles(token_hash,lease_id,legacy_profile,secret_ref,expires_at,created_at) VALUES($1,$2,'',$3,$4,now()+interval '1 second')`, strings.Repeat("d", 64), lease.ID(), "unrelated.secret", time.Now().UTC().Add(time.Minute))
	require.NoError(t, err)

	recovered, err := store.GetConnectionAccessOperation(ctx, access.ConnectionOperationCreate, assignment.ID, strings.Repeat("a", 64), time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, connection.ID, recovered.Connection.ID)
	require.Equal(t, lease.ID(), recovered.Lease.ID())
	require.True(t, recovered.ProfileAvailable)
	require.Equal(t, "atomic.secret", recovered.SecretRef)
}

func TestConnectionOperationSurvivesProfileDiscard(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	assignment, box := competitionAssignmentFixture(t, store, "operation-profile-lifecycle")
	lease := configuringAccessLease(t, "al-operation-profile-lifecycle", box, "10.250.0.66")
	connection, err := access.NewConnection("conn-operation-profile-lifecycle", assignment.ID, assignment.SandboxID, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	keyHash := strings.Repeat("e", 64)
	request := connectionAccessRequestFixture(connection, lease, access.ConnectionOperation{
		Type: access.ConnectionOperationCreate, AssignmentID: assignment.ID, ConnectionID: connection.ID,
		LeaseID: lease.ID(), IdempotencyKeyHash: keyHash,
	})
	require.NoError(t, store.CreateConnectionAccess(ctx, request))

	require.NoError(t, store.QueueAccessProfileCleanupsForLease(ctx, lease.ID()))
	cleanups, err := store.ListAccessProfileCleanups(ctx, "", 100)
	require.NoError(t, err)
	require.Equal(t, []access.AccessProfileCleanup{{LeaseID: lease.ID(), SecretRef: "atomic.secret"}}, cleanups)
	require.NoError(t, store.CompleteAccessProfileCleanup(ctx, cleanups[0]))
	var profiles, operations int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profiles WHERE lease_id=$1`, lease.ID()).Scan(&profiles))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM connection_operations WHERE lease_id=$1`, lease.ID()).Scan(&operations))
	require.Zero(t, profiles)
	require.Equal(t, 1, operations, "idempotency history must outlive the one-time profile")

	recovered, err := store.GetConnectionAccessOperation(ctx, access.ConnectionOperationCreate, assignment.ID, keyHash, time.Now().UTC())
	require.NoError(t, err)
	require.False(t, recovered.ProfileAvailable)
}

func TestConnectionOperationRejectsReplayAfterHistoricalLeaseIsReplaced(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	assignment, box := competitionAssignmentFixture(t, store, "historical-replay")
	historical := configuringAccessLease(t, "al-historical-replay", box, "10.250.0.69")
	connection, err := access.NewConnection("conn-historical-replay", assignment.ID, assignment.SandboxID, historical.ID(), historical.ExpiresAt())
	require.NoError(t, err)
	keyHash := strings.Repeat("9", 64)
	request := connectionAccessRequestFixture(connection, historical, access.ConnectionOperation{
		Type: access.ConnectionOperationCreate, AssignmentID: assignment.ID, ConnectionID: connection.ID,
		LeaseID: historical.ID(), IdempotencyKeyHash: keyHash,
	})
	require.NoError(t, store.CreateConnectionAccess(ctx, request))

	historicalExpected := historical.Version()
	require.NoError(t, historical.Activate("historical-operation"))
	require.NoError(t, store.UpdateAccessLease(ctx, historical, historicalExpected))
	connectionExpected := connection.Version
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, store.UpdateConnection(ctx, connection, connectionExpected))
	replacement := configuringAccessLease(t, "al-replay-replacement", box, "10.250.0.70")
	require.NoError(t, replacement.Activate("replacement-operation"))
	require.NoError(t, store.CreateAccessLease(ctx, replacement))
	connectionExpected = connection.Version
	require.NoError(t, connection.BeginRotation(replacement.ID(), replacement.ExpiresAt()))
	require.NoError(t, store.UpdateConnection(ctx, connection, connectionExpected))
	connectionExpected = connection.Version
	oldID, err := connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, store.PromoteConnectionWithLeaseRevoke(ctx, connection, connectionExpected, oldID))

	_, err = store.GetConnectionAccessOperation(ctx, access.ConnectionOperationCreate, assignment.ID, keyHash, time.Now().UTC())
	require.ErrorIs(t, err, sandbox.ErrConflict)
}

func TestUpdateConnectionAccessRollsBackPreparedAccessOnConflict(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	assignment, box := competitionAssignmentFixture(t, store, "atomic-rotate")
	oldLease := configuringAccessLease(t, "al-atomic-old", box, "10.250.0.62")
	require.NoError(t, oldLease.Activate("old-operation"))
	require.NoError(t, store.CreateAccessLease(ctx, oldLease))
	connection, err := access.NewConnection("conn-atomic-rotate", assignment.ID, assignment.SandboxID, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, store.CreateConnection(ctx, connection))
	newLease := configuringAccessLease(t, "al-atomic-new", box, "10.250.0.63")
	expected := connection.Version
	require.NoError(t, connection.BeginRotation(newLease.ID(), newLease.ExpiresAt()))
	request := connectionAccessRequestFixture(connection, newLease, access.ConnectionOperation{Type: access.ConnectionOperationRotate, AssignmentID: assignment.ID, ConnectionID: connection.ID, LeaseID: newLease.ID(), IdempotencyKeyHash: strings.Repeat("b", 64)})

	require.ErrorIs(t, store.UpdateConnectionAccess(ctx, request, expected+99, ""), sandbox.ErrConflict)
	_, err = store.GetAccessLease(ctx, newLease.ID())
	require.ErrorIs(t, err, sandbox.ErrNotFound)
	var intents, profiles, operations int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_apply:"+newLease.ID()).Scan(&intents))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profiles WHERE lease_id=$1`, newLease.ID()).Scan(&profiles))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM connection_operations WHERE lease_id=$1`, newLease.ID()).Scan(&operations))
	require.Zero(t, intents)
	require.Zero(t, profiles)
	require.Zero(t, operations)

	require.NoError(t, store.UpdateConnectionAccess(ctx, request, expected, ""))
	owned, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, newLease.ID(), owned.PendingLeaseID)
	_, err = store.GetAccessLease(ctx, newLease.ID())
	require.NoError(t, err)
	recovered, err := store.GetConnectionAccessOperation(ctx, access.ConnectionOperationRotate, connection.ID, strings.Repeat("b", 64), time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, newLease.ID(), recovered.Lease.ID())
	require.True(t, recovered.ProfileAvailable)
}

func TestRetryConnectionAccessAtomicallyOwnsReplacementAndRevokesOldPending(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	assignment, box := competitionAssignmentFixture(t, store, "atomic-retry")
	oldLease := configuringAccessLease(t, "al-retry-old", box, "10.250.0.64")
	require.NoError(t, oldLease.Fail())
	require.NoError(t, store.CreateAccessLease(ctx, oldLease))
	connection, err := access.NewConnection("conn-atomic-retry", assignment.ID, assignment.SandboxID, oldLease.ID(), oldLease.ExpiresAt())
	require.NoError(t, err)
	connection.MarkFailed()
	require.NoError(t, store.CreateConnection(ctx, connection))
	newLease := configuringAccessLease(t, "al-retry-new", box, "10.250.0.65")
	expected := connection.Version
	oldPending, err := connection.Retry(newLease.ID(), newLease.ExpiresAt())
	require.NoError(t, err)
	keyHash := strings.Repeat("f", 64)
	request := connectionAccessRequestFixture(connection, newLease, access.ConnectionOperation{
		Type: access.ConnectionOperationRetry, AssignmentID: assignment.ID, ConnectionID: connection.ID,
		LeaseID: newLease.ID(), IdempotencyKeyHash: keyHash,
	})

	require.NoError(t, store.UpdateConnectionAccess(ctx, request, expected, oldPending))
	owned, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, newLease.ID(), owned.PendingLeaseID)
	oldGot, err := store.GetAccessLease(ctx, oldLease.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoking, oldGot.State())
	var applyIntents, revokeIntents int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_apply:"+newLease.ID()).Scan(&applyIntents))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+oldLease.ID()).Scan(&revokeIntents))
	require.Equal(t, 1, applyIntents)
	require.Equal(t, 1, revokeIntents)
	recovered, err := store.GetConnectionAccessOperation(ctx, access.ConnectionOperationRetry, connection.ID, keyHash, time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, newLease.ID(), recovered.Lease.ID())
	require.True(t, recovered.ProfileAvailable)
}

func TestCompensateConnectionTimeoutAtomicallyPreservesCurrentAndRevokesPending(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	assignment, box := competitionAssignmentFixture(t, store, "timeout-rotation")
	current := configuringAccessLease(t, "al-timeout-current", box, "10.250.0.67")
	require.NoError(t, current.Activate("current-operation"))
	require.NoError(t, store.CreateAccessLease(ctx, current))
	pending := configuringAccessLease(t, "al-timeout-pending", box, "10.250.0.68")
	require.NoError(t, store.CreateAccessLease(ctx, pending))
	require.NoError(t, store.PutAccessProfileRecord(ctx, "timeout-token", pending.ID(), "timeout.secret", time.Now().UTC().Add(time.Hour)))
	connection, err := access.NewConnection("conn-timeout-rotation", assignment.ID, assignment.SandboxID, current.ID(), current.ExpiresAt())
	require.NoError(t, err)
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, connection.BeginRotation(pending.ID(), pending.ExpiresAt()))
	require.NoError(t, store.CreateConnection(ctx, connection))
	expected := connection.Version
	revokedID, err := connection.CompensatePendingTimeout(current.ExpiresAt())
	require.NoError(t, err)
	require.Equal(t, pending.ID(), revokedID)

	require.ErrorIs(t, store.CompensateConnectionTimeout(ctx, connection, expected+1, pending.ID()), sandbox.ErrConflict)
	unchanged, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, access.ConnectionRotating, unchanged.State)
	pendingUnchanged, err := store.GetAccessLease(ctx, pending.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessConfiguring, pendingUnchanged.State())

	require.NoError(t, store.CompensateConnectionTimeout(ctx, connection, expected, pending.ID()))
	got, err := store.GetConnection(ctx, connection.ID)
	require.NoError(t, err)
	require.Equal(t, access.ConnectionActive, got.State)
	require.Equal(t, current.ID(), got.CurrentLeaseID)
	require.Empty(t, got.PendingLeaseID)
	require.WithinDuration(t, current.ExpiresAt(), got.ExpiresAt, time.Microsecond)
	pendingGot, err := store.GetAccessLease(ctx, pending.ID())
	require.NoError(t, err)
	require.Equal(t, access.AccessRevoking, pendingGot.State())
	var intents int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM job_intents WHERE job_key=$1`, "access_revoke:"+pending.ID()).Scan(&intents))
	require.Equal(t, 1, intents)
	var cleanups int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profile_cleanups WHERE lease_id=$1`, pending.ID()).Scan(&cleanups))
	require.Equal(t, 1, cleanups)
}

func competitionAssignmentFixture(t *testing.T, store *Store, prefix string) (competition.Assignment, sandbox.Sandbox) {
	t.Helper()
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision(prefix, "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox(prefix+"-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	hash := sha256.Sum256([]byte(prefix + "-token"))
	require.NoError(t, store.CreateTeam(ctx, competition.Team{ID: prefix + "-team", Name: prefix + " Team", TokenHash: hash[:]}))
	require.NoError(t, store.CreateChallenge(ctx, competition.Challenge{ID: prefix + "-challenge", Name: prefix + " Challenge", RevisionID: revision.ID}))
	require.NoError(t, store.CreateAssignment(ctx, competition.Assignment{ID: prefix + "-assignment", TeamID: prefix + "-team", ChallengeID: prefix + "-challenge", SandboxID: box.ID()}))
	assignment, err := store.GetAssignment(ctx, prefix+"-assignment")
	require.NoError(t, err)
	return assignment, box
}

func configuringAccessLease(t *testing.T, id string, box sandbox.Sandbox, address string) access.AccessLease {
	t.Helper()
	lease, err := access.NewAccessLease(id, box.ID(), "public-"+id, "fingerprint-"+id, box.Generation(), netip.MustParseAddr(address), netip.MustParsePrefix("10.24.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, lease.BeginConfigure())
	return lease
}

func connectionAccessRequestFixture(connection access.Connection, lease access.AccessLease, operation access.ConnectionOperation) access.ConnectionAccessRequest {
	return access.ConnectionAccessRequest{
		Connection: connection,
		Lease:      lease,
		Job:        access.AccessJob{LeaseID: lease.ID(), SandboxID: lease.SandboxID(), Generation: lease.SandboxGeneration()},
		Profile:    access.AccessProfileMetadata{TokenHash: strings.Repeat("c", 64), SecretRef: "atomic.secret", ExpiresAt: time.Now().UTC().Add(time.Minute)},
		Operation:  operation,
	}
}

func TestEncryptedAccessProfileIsConsumedOnceWithoutPlaintextInDatabase(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("profile-encrypted", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("profile-encrypted-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-profile-encrypted", box.ID(), "public-key-profile", "fingerprint-profile", box.Generation(), netip.MustParseAddr("10.250.0.44"), netip.MustParsePrefix("10.23.43.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))
	secrets, err := secret.NewLocalStore(t.TempDir(), bytes.Repeat([]byte{7}, 32))
	require.NoError(t, err)
	profiles := &access.ProfileService{Records: store, Secrets: secrets}
	const profile = "[Interface]\nPrivateKey = plaintext-must-not-enter-postgres\n"
	require.NoError(t, profiles.PutAccessProfile(ctx, "one-time-token", lease.ID(), profile, time.Now().UTC().Add(time.Minute)))

	var legacy, ref string
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT legacy_profile,secret_ref FROM access_profiles WHERE lease_id=$1`, lease.ID()).Scan(&legacy, &ref))
	require.Empty(t, legacy)
	require.NotEmpty(t, ref)
	got, err := profiles.ConsumeAccessProfile(ctx, lease.ID(), "one-time-token", time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, profile, got)
	var cleanups int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profile_cleanups WHERE lease_id=$1 AND secret_ref=$2`, lease.ID(), ref).Scan(&cleanups))
	require.Equal(t, 1, cleanups, "consumption claim and cleanup enqueue must commit together")
	_, err = profiles.ConsumeAccessProfile(ctx, lease.ID(), "one-time-token", time.Now().UTC())
	require.ErrorIs(t, err, sandbox.ErrNotFound)

	count, err := profiles.ReconcileAccessProfileCleanups(ctx, 100)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	var records int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profiles WHERE lease_id=$1`, lease.ID()).Scan(&records))
	require.Zero(t, records)
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profile_cleanups WHERE lease_id=$1`, lease.ID()).Scan(&cleanups))
	require.Zero(t, cleanups)
}

func TestAccessProfileDiscardSnapshotDoesNotDeleteProfileCreatedLater(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("profile-discard-snapshot", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("profile-discard-snapshot-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-profile-discard-snapshot", box.ID(), "public-key-profile-discard", "fingerprint-profile-discard", box.Generation(), netip.MustParseAddr("10.250.0.47"), netip.MustParsePrefix("10.23.47.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))
	secrets, err := secret.NewLocalStore(t.TempDir(), bytes.Repeat([]byte{8}, 32))
	require.NoError(t, err)
	profiles := &access.ProfileService{Records: store, Secrets: secrets}
	require.NoError(t, profiles.PutAccessProfile(ctx, "snapshot-token", lease.ID(), "snapshot-profile", time.Now().UTC().Add(time.Hour)))
	require.NoError(t, profiles.DiscardAccessProfile(ctx, lease.ID()))
	require.NoError(t, profiles.PutAccessProfile(ctx, "later-token", lease.ID(), "later-profile", time.Now().UTC().Add(time.Hour)))

	count, err := profiles.ReconcileAccessProfileCleanups(ctx, 100)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	got, err := profiles.ConsumeAccessProfile(ctx, lease.ID(), "later-token", time.Now().UTC())
	require.NoError(t, err)
	require.Equal(t, "later-profile", got)
}

func TestAccessProfileConcurrentConsumeReturnsProfileOnce(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("profile-concurrent", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("profile-concurrent-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-profile-concurrent", box.ID(), "public-key-profile-concurrent", "fingerprint-profile-concurrent", box.Generation(), netip.MustParseAddr("10.250.0.48"), netip.MustParsePrefix("10.23.48.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))
	secrets, err := secret.NewLocalStore(t.TempDir(), bytes.Repeat([]byte{9}, 32))
	require.NoError(t, err)
	profiles := &access.ProfileService{Records: store, Secrets: secrets}
	require.NoError(t, profiles.PutAccessProfile(ctx, "concurrent-token", lease.ID(), "concurrent-profile", time.Now().UTC().Add(time.Hour)))

	errs := make(chan error, 2)
	for range 2 {
		go func() {
			_, consumeErr := profiles.ConsumeAccessProfile(ctx, lease.ID(), "concurrent-token", time.Now().UTC())
			errs <- consumeErr
		}()
	}
	first, second := <-errs, <-errs
	require.True(t, (first == nil) != (second == nil), "exactly one concurrent request must consume the profile: %v / %v", first, second)
}

func TestDueProfileCleanupDiscoveryRecoversMissedDiscard(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("profile-due-cleanup", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("profile-due-cleanup-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	lease, err := access.NewAccessLease("al-profile-due-cleanup", box.ID(), "public-key-profile-due", "fingerprint-profile-due", box.Generation(), netip.MustParseAddr("10.250.0.49"), netip.MustParsePrefix("10.23.49.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))
	secrets, err := secret.NewLocalStore(t.TempDir(), bytes.Repeat([]byte{10}, 32))
	require.NoError(t, err)
	profiles := &access.ProfileService{Records: store, Secrets: secrets}
	require.NoError(t, profiles.PutAccessProfile(ctx, "due-token", lease.ID(), "due-profile", time.Now().UTC().Add(time.Hour)))
	_, err = store.Pool().Exec(ctx, `UPDATE access_leases SET state='failed' WHERE id=$1`, lease.ID())
	require.NoError(t, err)

	count, err := profiles.ReconcileAccessProfileCleanups(ctx, 100)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	var records int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM access_profiles WHERE lease_id=$1`, lease.ID()).Scan(&records))
	require.Zero(t, records)
}

func TestPrometheusMetricsRemainAvailableBeforeRiverMigration(t *testing.T) {
	store := testStore(t)
	body, err := store.PrometheusMetrics(context.Background())
	require.NoError(t, err)
	require.Contains(t, body, "# HELP cyberfield_sandboxes")
	require.Contains(t, body, "# HELP cyberfield_river_jobs")
	require.Contains(t, body, "cyberfield_river_oldest_snooze_age_seconds")
}

func TestCompetitionConnectionRoundTripEnforcesOneConnectionPerAssignment(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("competition", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("competition-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))
	hash := sha256.Sum256([]byte("team-token"))
	require.NoError(t, store.CreateTeam(ctx, competition.Team{ID: "team-a", Name: "Team A", TokenHash: hash[:]}))
	require.NoError(t, store.CreateChallenge(ctx, competition.Challenge{ID: "challenge-a", Name: "Challenge A", RevisionID: revision.ID}))
	require.NoError(t, store.CreateAssignment(ctx, competition.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: box.ID()}))
	assignment, err := store.GetAssignment(ctx, "assignment-a")
	require.NoError(t, err)

	lease, err := access.NewAccessLease("al-competition", box.ID(), "public-key", "fingerprint", 1, netip.MustParseAddr("10.250.0.50"), netip.MustParsePrefix("10.10.0.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))
	connection, err := access.NewConnection("conn-a", assignment.ID, assignment.SandboxID, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	require.NoError(t, store.CreateConnection(ctx, connection))
	got, err := store.GetConnectionByAssignment(ctx, assignment.ID)
	require.NoError(t, err)
	require.Equal(t, connection.ID, got.ID)
	require.Equal(t, connection.PendingLeaseID, got.PendingLeaseID)
	require.Equal(t, connection.State, got.State)
	require.WithinDuration(t, connection.ExpiresAt, got.ExpiresAt, time.Microsecond)

	duplicate := connection
	duplicate.ID = "conn-b"
	require.Error(t, store.CreateConnection(ctx, duplicate))
	team, err := store.GetTeamByTokenHash(ctx, hash[:])
	require.NoError(t, err)
	require.Equal(t, "team-a", team.ID)
}

func TestCompetitionMutationsWriteAuditEventsTransactionally(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	revision, err := scenario.NewScenarioRevision("competition-audit", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("competition-audit-001", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.CreateSandboxes(ctx, []sandbox.Sandbox{box}))

	hash := sha256.Sum256([]byte("audited-team-token"))
	team := competition.Team{ID: "audited-team", Name: "Audited Team", TokenHash: hash[:]}
	require.NoError(t, store.CreateTeam(competition.WithAuditMetadata(ctx, competition.AuditMetadata{
		ActorType: "admin", ActorID: "admin", Action: "team.create", ResourceType: "team", ResourceID: team.ID,
	}), team))

	challenge := competition.Challenge{ID: "audited-challenge", Name: "Audited Challenge", RevisionID: revision.ID}
	require.NoError(t, store.CreateChallenge(competition.WithAuditMetadata(ctx, competition.AuditMetadata{
		ActorType: "admin", ActorID: "admin", Action: "challenge.create", ResourceType: "challenge", ResourceID: challenge.ID,
	}), challenge))

	assignment := competition.Assignment{ID: "audited-assignment", TeamID: team.ID, ChallengeID: challenge.ID, SandboxID: box.ID()}
	require.NoError(t, store.CreateAssignment(competition.WithAuditMetadata(ctx, competition.AuditMetadata{
		ActorType: "admin", ActorID: "admin", Action: "assignment.create", ResourceType: "assignment", ResourceID: assignment.ID,
	}), assignment))

	lease, err := access.NewAccessLease("al-audited", box.ID(), "public-key-audited", "fingerprint-audited", box.Generation(), netip.MustParseAddr("10.250.0.51"), netip.MustParsePrefix("10.10.1.0/24"), time.Now().UTC().Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, store.CreateAccessLease(ctx, lease))
	connection, err := access.NewConnection("connection-audited", assignment.ID, assignment.SandboxID, lease.ID(), lease.ExpiresAt())
	require.NoError(t, err)
	require.NoError(t, store.CreateConnection(competition.WithAuditMetadata(ctx, competition.AuditMetadata{
		ActorType: "team", ActorID: team.ID, Action: "connection.create", ResourceType: "connection",
	}), connection))

	expectedVersion := connection.Version
	_, err = connection.PromotePending()
	require.NoError(t, err)
	require.NoError(t, store.UpdateConnection(competition.WithAuditMetadata(ctx, competition.AuditMetadata{
		ActorType: "team", ActorID: team.ID, Action: "connection.activate", ResourceType: "connection", ResourceID: connection.ID,
	}), connection, expectedVersion))

	rows, err := store.Pool().Query(ctx, `SELECT actor_type,actor_id,action,resource_type,resource_id FROM audit_events ORDER BY id`)
	require.NoError(t, err)
	defer rows.Close()
	var got []competition.AuditMetadata
	for rows.Next() {
		var event competition.AuditMetadata
		require.NoError(t, rows.Scan(&event.ActorType, &event.ActorID, &event.Action, &event.ResourceType, &event.ResourceID))
		got = append(got, event)
	}
	require.NoError(t, rows.Err())
	require.Equal(t, []competition.AuditMetadata{
		{ActorType: "admin", ActorID: "admin", Action: "team.create", ResourceType: "team", ResourceID: team.ID},
		{ActorType: "admin", ActorID: "admin", Action: "challenge.create", ResourceType: "challenge", ResourceID: challenge.ID},
		{ActorType: "admin", ActorID: "admin", Action: "assignment.create", ResourceType: "assignment", ResourceID: assignment.ID},
		{ActorType: "team", ActorID: team.ID, Action: "connection.create", ResourceType: "connection", ResourceID: connection.ID},
		{ActorType: "team", ActorID: team.ID, Action: "connection.activate", ResourceType: "connection", ResourceID: connection.ID},
	}, got)
}

func TestCompetitionMutationRollsBackWhenAuditCannotBeWritten(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	tests := []struct {
		name     string
		teamID   string
		metadata competition.AuditMetadata
	}{
		{
			name:   "missing required metadata",
			teamID: "rollback-missing",
			metadata: competition.AuditMetadata{
				ActorType: "admin", ActorID: "admin", ResourceType: "team", ResourceID: "rollback-missing",
			},
		},
		{
			name:   "database rejects actor type",
			teamID: "rollback-actor",
			metadata: competition.AuditMetadata{
				ActorType: "operator", ActorID: "operator", Action: "team.create", ResourceType: "team", ResourceID: "rollback-actor",
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			hash := sha256.Sum256([]byte(test.teamID + "-token"))
			err := store.CreateTeam(competition.WithAuditMetadata(ctx, test.metadata), competition.Team{ID: test.teamID, Name: test.teamID, TokenHash: hash[:]})
			require.Error(t, err)
			var teams, events int
			require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM teams WHERE id=$1`, test.teamID).Scan(&teams))
			require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE resource_id=$1`, test.teamID).Scan(&events))
			require.Zero(t, teams)
			require.Zero(t, events)
		})
	}
}

func TestCompetitionMutationWithoutAuditMetadataRemainsValid(t *testing.T) {
	store := testStore(t)
	ctx := context.Background()
	hash := sha256.Sum256([]byte("worker-team-token"))
	require.NoError(t, store.CreateTeam(ctx, competition.Team{ID: "worker-team", Name: "Worker Team", TokenHash: hash[:]}))

	var teams, events int
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM teams WHERE id='worker-team'`).Scan(&teams))
	require.NoError(t, store.Pool().QueryRow(ctx, `SELECT count(*) FROM audit_events WHERE resource_id='worker-team'`).Scan(&events))
	require.Equal(t, 1, teams)
	require.Zero(t, events)
}

func sandboxWithOperation(t *testing.T, id, revisionID, provider, externalID string) sandbox.Sandbox {
	t.Helper()
	box, err := sandbox.NewSandbox(id, revisionID, provider)
	require.NoError(t, err)
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, box.MarkProviderRun(providerOperationWithInstanceKey(t, externalID, id+"-instance")))
	return box
}

func providerOperationWithInstanceKey(t *testing.T, externalID, key string) sandbox.ProviderOperation {
	t.Helper()
	handle, err := sandbox.NewProviderHandle(json.RawMessage(`{"resource":"opaque"}`))
	require.NoError(t, err)
	return sandbox.ProviderOperation{ExternalID: externalID, InstanceKey: key, Status: sandbox.OperationRunning, Handle: handle}
}

func sandboxWithInstanceKey(t *testing.T, id, revisionID, provider, key string) sandbox.Sandbox {
	t.Helper()
	box, err := sandbox.NewSandbox(id, revisionID, provider)
	require.NoError(t, err)
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, box.MarkProviderRun(providerOperationWithInstanceKey(t, id+"-run", key)))
	return box
}

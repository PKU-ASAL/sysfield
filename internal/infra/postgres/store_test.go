package postgres

import (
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
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/infra/postgres/migrations"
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

package integration

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/adapters/postgres"
	riveradapter "github.com/pku-asal/cyberfield/internal/adapters/river"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	testdb "github.com/pku-asal/cyberfield/internal/testkit/postgres"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/stretchr/testify/require"
)

func TestProvisionResumesAfterWorkerRestart(t *testing.T) {
	dsn := os.Getenv("CYBERFIELD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CYBERFIELD_TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx := context.Background()
	dsn = testdb.IsolatedDSN(t, dsn)
	store, err := postgres.Open(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(store.Close)
	require.NoError(t, store.ResetForTest(ctx))
	revision, err := scenario.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("box-a", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(ctx, []sandbox.Sandbox{box}))
	provider := &integrationProvider{}
	job := sandbox.ProvisionJob{SandboxID: box.ID(), Generation: box.Generation()}
	firstWorker := sandbox.NewProvisioner(store, store, store, provider)
	require.ErrorIs(t, firstWorker.Handle(ctx, job), sandbox.ErrRetry)
	require.ErrorIs(t, firstWorker.Handle(ctx, job), sandbox.ErrRetry)
	persisted, err := store.GetSandbox(ctx, box.ID())
	require.NoError(t, err)
	require.NotEmpty(t, persisted.ProviderOperation().ExternalID)

	secondWorker := sandbox.NewProvisioner(store, store, store, provider)
	require.NoError(t, secondWorker.Handle(ctx, job))
	require.Equal(t, 1, provider.provisionCount())
	persisted, err = store.GetSandbox(ctx, box.ID())
	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxInitializing, persisted.State())
	initializer := initialization.NewInitializer(store, store, nil, nil, nil, "http://unused", 3)
	require.NoError(t, initializer.Handle(ctx, initialization.InitializationJob{SandboxID: box.ID(), Generation: box.Generation()}))
	persisted, err = store.GetSandbox(ctx, box.ID())
	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxVerifying, persisted.State())
	verifier := initialization.NewInitializationVerifier(store, store, nil, nil, "http://unused", 3)
	require.NoError(t, verifier.Handle(ctx, initialization.VerificationJob{SandboxID: box.ID(), Generation: box.Generation()}))
	persisted, err = store.GetSandbox(ctx, box.ID())
	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxReady, persisted.State())
	for _, eventType := range []sandbox.EventType{sandbox.EventSandboxInitializing, sandbox.EventSandboxVerifying, sandbox.EventSandboxReady} {
		count, countErr := store.CountDomainEventsForTest(ctx, box.ID(), eventType)
		require.NoError(t, countErr)
		require.Equal(t, 1, count, eventType)
	}
}

func TestProvisionRunsThroughPostgresAndRiver(t *testing.T) {
	dsn := os.Getenv("CYBERFIELD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CYBERFIELD_TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx := context.Background()
	dsn = testdb.IsolatedDSN(t, dsn)
	store, err := postgres.Open(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(store.Close)
	require.NoError(t, store.ResetForTest(ctx))
	pool, err := pgxpool.New(ctx, dsn)
	require.NoError(t, err)
	t.Cleanup(pool.Close)
	driver := riverpgxv5.New(pool)
	migrator, err := rivermigrate.New(driver, nil)
	require.NoError(t, err)
	_, err = migrator.Migrate(ctx, rivermigrate.DirectionUp, nil)
	require.NoError(t, err)
	_, err = pool.Exec(ctx, `DELETE FROM river_job`)
	require.NoError(t, err)

	revision, err := scenario.NewScenarioRevision("river-campus", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := sandbox.NewSandbox("river-box", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(ctx, []sandbox.Sandbox{box}))
	provider := &integrationProvider{}
	operationPersisted := make(chan struct{})
	workflowStore := &operationSignalStore{Store: store, persisted: operationPersisted}
	provisioner := sandbox.NewProvisioner(store, workflowStore, store, provider).WithRetryAfter(10 * time.Millisecond)
	workers := river.NewWorkers()
	river.AddWorker(workers, riveradapter.NewProvisionWorker(provisioner.Handle))
	client, err := river.NewClient(driver, &river.Config{Queues: integrationQueues(1), Workers: workers})
	require.NoError(t, err)
	dispatcher := riveradapter.NewDispatcher(store, riveradapter.NewRiverInserter(client), time.Minute)
	dispatched, err := dispatcher.Dispatch(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, 1, dispatched)
	require.NoError(t, client.Start(ctx))
	var firstStopMu sync.Mutex
	firstStopped := false
	stopFirst := func(stopCtx context.Context) error {
		firstStopMu.Lock()
		defer firstStopMu.Unlock()
		if firstStopped {
			return nil
		}
		stopErr := client.Stop(stopCtx)
		if stopErr == nil {
			firstStopped = true
		}
		return stopErr
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cleanupCancel()
		if cleanupErr := stopFirst(cleanupCtx); cleanupErr != nil {
			t.Errorf("stop first provision client: %v", cleanupErr)
		}
	})
	select {
	case <-operationPersisted:
	case <-time.After(5 * time.Second):
		t.Fatal("provider operation was not persisted")
	}
	require.NoError(t, stopFirst(ctx))
	require.Equal(t, 1, provider.provisionCount())
	require.Equal(t, 0, provider.observeCount())
	persisted, err := store.GetSandbox(ctx, box.ID())
	require.NoError(t, err)
	require.Equal(t, "operation-a", persisted.ProviderOperation().ExternalID)
	require.Equal(t, sandbox.SandboxProvisioning, persisted.State())

	restartedWorkers := river.NewWorkers()
	restartedProvisioner := sandbox.NewProvisioner(store, store, store, provider).WithRetryAfter(10 * time.Millisecond)
	river.AddWorker(restartedWorkers, riveradapter.NewProvisionWorker(restartedProvisioner.Handle))
	initializer := initialization.NewInitializer(store, store, nil, nil, nil, "http://unused", 3)
	verifier := initialization.NewInitializationVerifier(store, store, nil, nil, "http://unused", 3)
	river.AddWorker(restartedWorkers, riveradapter.NewInitializeWorker(initializer.Handle).WithFinalizer(initializer.FinalizeFailure))
	river.AddWorker(restartedWorkers, riveradapter.NewVerifyWorker(verifier.Handle).WithFinalizer(verifier.FinalizeFailure))
	restarted, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Queues: integrationQueues(1), Workers: restartedWorkers})
	require.NoError(t, err)
	restartedRuntime := startInitializationRuntime(t, ctx, store, restarted)
	require.Eventually(t, func() bool {
		current, getErr := store.GetSandbox(ctx, box.ID())
		return getErr == nil && current.State() == sandbox.SandboxReady
	}, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, restartedRuntime.Stop(ctx))
	require.Equal(t, 1, provider.provisionCount())
	require.GreaterOrEqual(t, provider.observeCount(), 1)
	for _, eventType := range []sandbox.EventType{sandbox.EventSandboxInitializing, sandbox.EventSandboxVerifying, sandbox.EventSandboxReady} {
		count, countErr := store.CountDomainEventsForTest(ctx, box.ID(), eventType)
		require.NoError(t, countErr)
		require.Equal(t, 1, count, eventType)
	}
}

func integrationQueues(maxWorkers int) map[string]river.QueueConfig {
	return map[string]river.QueueConfig{
		river.QueueDefault:       {MaxWorkers: maxWorkers},
		"competition-parallel":   {MaxWorkers: maxWorkers},
		"competition-serialized": {MaxWorkers: 1},
	}
}

type integrationProvider struct {
	mu         sync.Mutex
	provisions int
	observes   int
}

func (*integrationProvider) PrepareProvision(sandbox.ProvisionRequest) (sandbox.ProviderOperation, error) {
	h, _ := sandbox.NewProviderHandle(json.RawMessage(`{"topology":"box-a"}`))
	return sandbox.ProviderOperation{ExternalID: "operation-a", InstanceKey: "box-a", Status: sandbox.OperationPending, Handle: h}, nil
}

func (p *integrationProvider) Provision(context.Context, sandbox.ProvisionRequest) (sandbox.ProviderOperation, error) {
	p.mu.Lock()
	p.provisions++
	p.mu.Unlock()
	h, _ := sandbox.NewProviderHandle(json.RawMessage(`{"topology":"box-a"}`))
	return sandbox.ProviderOperation{ExternalID: "operation-a", InstanceKey: "box-a", Status: sandbox.OperationRunning, Handle: h}, nil
}
func (p *integrationProvider) ObserveOperation(_ context.Context, op sandbox.ProviderOperation) (sandbox.ProviderOperation, error) {
	p.mu.Lock()
	p.observes++
	p.mu.Unlock()
	op.Status = sandbox.OperationSucceeded
	return op, nil
}
func (*integrationProvider) Health(context.Context, sandbox.ProviderHandle) (sandbox.HealthObservation, error) {
	return sandbox.HealthObservation{Status: sandbox.HealthHealthy, ObservedAt: time.Now()}, nil
}
func (p *integrationProvider) provisionCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.provisions
}

func (p *integrationProvider) observeCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.observes
}

type operationSignalStore struct {
	*postgres.Store
	persisted chan struct{}
	once      sync.Once
}

func (s *operationSignalStore) UpdateSandbox(ctx context.Context, box sandbox.Sandbox, expected int64) error {
	err := s.Store.UpdateSandbox(ctx, box, expected)
	if err == nil && box.ProviderOperation().ExternalID != "" {
		s.once.Do(func() { close(s.persisted) })
	}
	return err
}

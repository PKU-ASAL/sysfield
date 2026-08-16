package integration

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/infra/jobs"
	"github.com/pku-asal/cyberfield/internal/infra/postgres"
	"github.com/pku-asal/cyberfield/internal/testdb"
	"github.com/pku-asal/cyberfield/internal/workflow"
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
	revision, err := core.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := core.NewSandbox("box-a", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(ctx, []core.Sandbox{box}))
	provider := &integrationProvider{}
	job := core.ProvisionJob{SandboxID: box.ID(), Generation: box.Generation()}
	firstWorker := workflow.NewProvisioner(store, store, store, provider)
	require.ErrorIs(t, firstWorker.Handle(ctx, job), workflow.ErrRetry)
	require.ErrorIs(t, firstWorker.Handle(ctx, job), workflow.ErrRetry)
	persisted, err := store.GetSandbox(ctx, box.ID())
	require.NoError(t, err)
	require.NotEmpty(t, persisted.ProviderOperation().ExternalID)

	secondWorker := workflow.NewProvisioner(store, store, store, provider)
	require.ErrorIs(t, secondWorker.Handle(ctx, job), workflow.ErrRetry)
	require.NoError(t, secondWorker.Handle(ctx, job))
	require.Equal(t, 1, provider.provisionCount())
	persisted, err = store.GetSandbox(ctx, box.ID())
	require.NoError(t, err)
	require.Equal(t, core.SandboxInitializing, persisted.State())
	initializer := workflow.NewInitializer(store, store, nil, nil, nil, "http://unused", 3)
	require.NoError(t, initializer.Handle(ctx, core.InitializationJob{SandboxID: box.ID(), Generation: box.Generation()}))
	persisted, err = store.GetSandbox(ctx, box.ID())
	require.NoError(t, err)
	require.Equal(t, core.SandboxVerifying, persisted.State())
	verifier := workflow.NewInitializationVerifier(store, store, nil, nil, "http://unused", 3)
	require.NoError(t, verifier.Handle(ctx, core.VerificationJob{SandboxID: box.ID(), Generation: box.Generation()}))
	persisted, err = store.GetSandbox(ctx, box.ID())
	require.NoError(t, err)
	require.Equal(t, core.SandboxReady, persisted.State())
	for _, eventType := range []core.EventType{core.EventSandboxInitializing, core.EventSandboxVerifying, core.EventSandboxReady} {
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

	revision, err := core.NewScenarioRevision("river-campus", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	box, err := core.NewSandbox("river-box", revision.ID, revision.Provider)
	require.NoError(t, err)
	require.NoError(t, store.PrepareSandboxes(ctx, []core.Sandbox{box}))
	provider := &integrationProvider{}
	operationPersisted := make(chan struct{})
	workflowStore := &operationSignalStore{Store: store, persisted: operationPersisted}
	provisioner := workflow.NewProvisioner(store, workflowStore, store, provider).WithRetryAfter(10 * time.Millisecond)
	workers := river.NewWorkers()
	river.AddWorker(workers, jobs.NewProvisionWorker(provisioner.Handle))
	client, err := river.NewClient(driver, &river.Config{Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 1}}, Workers: workers})
	require.NoError(t, err)
	dispatcher := jobs.NewDispatcher(store, jobs.NewRiverInserter(client), time.Minute)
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
	require.Equal(t, core.SandboxProvisioning, persisted.State())

	restartedWorkers := river.NewWorkers()
	restartedProvisioner := workflow.NewProvisioner(store, store, store, provider).WithRetryAfter(10 * time.Millisecond)
	river.AddWorker(restartedWorkers, jobs.NewProvisionWorker(restartedProvisioner.Handle))
	initializer := workflow.NewInitializer(store, store, nil, nil, nil, "http://unused", 3)
	verifier := workflow.NewInitializationVerifier(store, store, nil, nil, "http://unused", 3)
	river.AddWorker(restartedWorkers, jobs.NewInitializeWorker(initializer.Handle).WithFinalizer(initializer.FinalizeFailure))
	river.AddWorker(restartedWorkers, jobs.NewVerifyWorker(verifier.Handle).WithFinalizer(verifier.FinalizeFailure))
	restarted, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 1}}, Workers: restartedWorkers})
	require.NoError(t, err)
	restartedRuntime := startInitializationRuntime(t, ctx, store, restarted)
	require.Eventually(t, func() bool {
		current, getErr := store.GetSandbox(ctx, box.ID())
		return getErr == nil && current.State() == core.SandboxReady
	}, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, restartedRuntime.Stop(ctx))
	require.Equal(t, 1, provider.provisionCount())
	require.GreaterOrEqual(t, provider.observeCount(), 1)
	for _, eventType := range []core.EventType{core.EventSandboxInitializing, core.EventSandboxVerifying, core.EventSandboxReady} {
		count, countErr := store.CountDomainEventsForTest(ctx, box.ID(), eventType)
		require.NoError(t, countErr)
		require.Equal(t, 1, count, eventType)
	}
}

type integrationProvider struct {
	mu         sync.Mutex
	provisions int
	observes   int
}

func (p *integrationProvider) Provision(context.Context, core.ProvisionRequest) (core.ProviderOperation, error) {
	p.mu.Lock()
	p.provisions++
	p.mu.Unlock()
	h, _ := core.NewProviderHandle(json.RawMessage(`{"topology":"box-a"}`))
	return core.ProviderOperation{ExternalID: "operation-a", InstanceKey: "box-a", Status: core.OperationRunning, Handle: h}, nil
}
func (p *integrationProvider) ObserveOperation(_ context.Context, op core.ProviderOperation) (core.ProviderOperation, error) {
	p.mu.Lock()
	p.observes++
	p.mu.Unlock()
	op.Status = core.OperationSucceeded
	return op, nil
}
func (*integrationProvider) Health(context.Context, core.ProviderHandle) (core.HealthObservation, error) {
	return core.HealthObservation{Status: core.HealthHealthy, ObservedAt: time.Now()}, nil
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

func (s *operationSignalStore) UpdateSandbox(ctx context.Context, box core.Sandbox, expected int64) error {
	err := s.Store.UpdateSandbox(ctx, box, expected)
	if err == nil && box.ProviderOperation().ExternalID != "" {
		s.once.Do(func() { close(s.persisted) })
	}
	return err
}

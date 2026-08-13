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
	firstWorker := workflow.NewProvisioner(store, store, provider)
	require.ErrorIs(t, firstWorker.Handle(ctx, job), workflow.ErrRetry)
	require.ErrorIs(t, firstWorker.Handle(ctx, job), workflow.ErrRetry)
	persisted, err := store.GetSandbox(ctx, box.ID())
	require.NoError(t, err)
	require.NotEmpty(t, persisted.ProviderOperation().ExternalID)

	secondWorker := workflow.NewProvisioner(store, store, provider)
	require.ErrorIs(t, secondWorker.Handle(ctx, job), workflow.ErrRetry)
	require.NoError(t, secondWorker.Handle(ctx, job))
	require.Equal(t, 1, provider.provisionCount())
	persisted, err = store.GetSandbox(ctx, box.ID())
	require.NoError(t, err)
	require.Equal(t, core.SandboxReady, persisted.State())
	count, err := store.CountDomainEventsForTest(ctx, box.ID(), core.EventSandboxReady)
	require.NoError(t, err)
	require.Equal(t, 1, count)
}

func TestProvisionRunsThroughPostgresAndRiver(t *testing.T) {
	dsn := os.Getenv("CYBERFIELD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CYBERFIELD_TEST_DATABASE_URL is not set; skipping PostgreSQL integration test")
	}
	ctx := context.Background()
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
	provisioner := workflow.NewProvisioner(store, store, provider).WithRetryAfter(10 * time.Millisecond)
	workers := river.NewWorkers()
	river.AddWorker(workers, jobs.NewProvisionWorker(provisioner.Handle))
	client, err := river.NewClient(driver, &river.Config{Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 1}}, Workers: workers})
	require.NoError(t, err)
	dispatcher := jobs.NewDispatcher(store, jobs.NewRiverInserter(client), time.Minute)
	dispatched, err := dispatcher.Dispatch(ctx, 10)
	require.NoError(t, err)
	require.Equal(t, 1, dispatched)
	require.NoError(t, client.Start(ctx))
	require.Eventually(t, func() bool {
		persisted, getErr := store.GetSandbox(ctx, box.ID())
		return getErr == nil && persisted.State() == core.SandboxReady
	}, 5*time.Second, 20*time.Millisecond)
	require.NoError(t, client.Stop(ctx))
	require.Equal(t, 1, provider.provisionCount())

	// A restarted worker sees no undispatched intent and cannot duplicate mutation.
	restarted, err := river.NewClient(riverpgxv5.New(pool), &river.Config{Queues: map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 1}}, Workers: workers})
	require.NoError(t, err)
	require.NoError(t, restarted.Start(ctx))
	require.NoError(t, restarted.Stop(ctx))
	require.Equal(t, 1, provider.provisionCount())
}

type integrationProvider struct {
	mu         sync.Mutex
	provisions int
}

func (p *integrationProvider) Provision(context.Context, core.ProvisionRequest) (core.ProviderOperation, error) {
	p.mu.Lock()
	p.provisions++
	p.mu.Unlock()
	h, _ := core.NewProviderHandle(json.RawMessage(`{"topology":"box-a"}`))
	return core.ProviderOperation{ExternalID: "operation-a", InstanceKey: "box-a", Status: core.OperationRunning, Handle: h}, nil
}
func (*integrationProvider) ObserveOperation(_ context.Context, op core.ProviderOperation) (core.ProviderOperation, error) {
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

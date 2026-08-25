package integration

import (
	"context"
	"os"
	"sync"
	"testing"

	"github.com/pku-asal/cyberfield/internal/adapters/postgres"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	testdb "github.com/pku-asal/cyberfield/internal/testkit/postgres"
	"github.com/stretchr/testify/require"
)

func TestPrepareScenarioConcurrentCallsConverge(t *testing.T) {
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
	revision, err := scenario.NewScenarioRevision("concurrent-campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR}`))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))

	start := make(chan struct{})
	errs := make(chan error, 2)
	ids := make(chan []string, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	for range 2 {
		go func() {
			service := scenario.NewService(store, sandbox.NewService(store, store))
			ready.Done()
			<-start
			got, prepareErr := service.PrepareScenario(ctx, revision.ID, 2)
			ids <- got
			errs <- prepareErr
		}()
	}
	ready.Wait()
	close(start)
	first, second := <-ids, <-ids
	require.NoError(t, <-errs)
	require.NoError(t, <-errs)
	require.Equal(t, first, second)
	sandboxes, err := store.ListSandboxes(ctx)
	require.NoError(t, err)
	require.Len(t, sandboxes, 2)
	intentCount, err := store.CountJobIntentsForTest(ctx)
	require.NoError(t, err)
	require.Equal(t, 2, intentCount)
	for _, box := range sandboxes {
		count, countErr := store.CountDomainEventsForTest(ctx, box.ID(), sandbox.EventSandboxProvisionRequested)
		require.NoError(t, countErr)
		require.Equal(t, 1, count)
	}
}

func TestPrepareRejectsUnknownPlaceholderWithoutPersistingWork(t *testing.T) {
	dsn := os.Getenv("CYBERFIELD_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("CYBERFIELD_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	store, err := postgres.Open(ctx, testdb.IsolatedDSN(t, dsn))
	require.NoError(t, err)
	t.Cleanup(store.Close)
	revision, err := scenario.NewScenarioRevision("invalid-campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR} ${CYBERFIELD_UNKNOWN}`))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(ctx, revision))
	_, err = scenario.NewService(store, sandbox.NewService(store, store)).PrepareScenario(ctx, revision.ID, 2)
	require.ErrorContains(t, err, "unsupported")
	boxes, err := store.ListSandboxes(ctx)
	require.NoError(t, err)
	require.Empty(t, boxes)
	jobs, err := store.CountJobIntentsForTest(ctx)
	require.NoError(t, err)
	require.Zero(t, jobs)
}

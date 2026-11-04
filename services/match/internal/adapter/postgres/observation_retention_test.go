package postgres_test

import (
	"context"
	"errors"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	obs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationarchive"
	"github.com/stretchr/testify/require"
	"sync"
	"testing"
)

func TestObservationMaintenanceClaimReplayAndCatalog(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := context.Background()
	store := postgres.NewObservationRetentionStore(pool)
	seg := obs.Segment{Topology: randomID(t, "cf-retention"), Sequence: 1, SourceFile: "events-00000000000000000001.jsonl", LogicalBytes: 42, EventCount: 2, SHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", State: obs.StateSealed}
	require.NoError(t, store.UpsertSegment(ctx, seg))
	require.NoError(t, store.UpsertSegment(ctx, seg))
	require.NoError(t, store.Enqueue(ctx, seg.Topology, seg.Sequence, "compress"))
	require.NoError(t, store.Enqueue(ctx, seg.Topology, seg.Sequence, "compress"))
	first, err := store.Claim(ctx, "worker-a", 30, "compress")
	require.NoError(t, err)
	require.Equal(t, 1, first.Attempts)
	_, err = store.Claim(ctx, "worker-b", 30, "compress")
	require.ErrorIs(t, err, obs.ErrNoTask)
	require.Error(t, store.Complete(ctx, first.ID, "wrong-token"))
	require.NoError(t, store.Fail(ctx, first.ID, first.LeaseToken, "unavailable"))
	_, err = pool.Exec(ctx, `UPDATE observation_maintenance_tasks SET next_attempt_at=now() WHERE id=$1`, first.ID)
	require.NoError(t, err)
	second, err := store.Claim(ctx, "worker-b", 30, "compress")
	require.NoError(t, err)
	require.Equal(t, 2, second.Attempts)
	require.ErrorIs(t, store.Complete(ctx, second.ID, first.LeaseToken), obs.ErrStaleClaim)
	require.NoError(t, store.Complete(ctx, second.ID, second.LeaseToken))
	_, err = store.Claim(ctx, "worker-c", 30, "compress")
	require.ErrorIs(t, err, obs.ErrNoTask)
	got, err := store.ListSegments(ctx, seg.Topology)
	require.NoError(t, err)
	require.Len(t, got, 1)
	require.Equal(t, seg, got[0])
}
func TestMaintenanceOnlyOneConcurrentClaim(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := context.Background()
	store := postgres.NewObservationRetentionStore(pool)
	require.NoError(t, store.Enqueue(ctx, randomID(t, "cf-concurrent"), 1, "seal"))
	var wg sync.WaitGroup
	claims := make(chan int64, 2)
	errs := make(chan error, 2)
	for _, owner := range []string{"a", "b"} {
		wg.Add(1)
		go func(owner string) {
			defer wg.Done()
			task, err := store.Claim(ctx, owner, 30, "seal")
			if err == nil {
				claims <- task.ID
			}
			errs <- err
		}(owner)
	}
	wg.Wait()
	close(claims)
	close(errs)
	var won int
	for range claims {
		won++
	}
	require.Equal(t, 1, won)
	errsSeen := 0
	for err := range errs {
		if errors.Is(err, obs.ErrNoTask) {
			errsSeen++
		}
	}
	require.Equal(t, 1, errsSeen)
}

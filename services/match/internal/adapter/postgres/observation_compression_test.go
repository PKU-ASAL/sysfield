package postgres_test

import (
	"fmt"
	archive "git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationcompression"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/postgres"
	obs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationarchive"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompressionCatalogAndTaskCommitAtomically(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	s := postgres.NewObservationRetentionStore(pool)
	seg := obs.Segment{Topology: randomID(t, "cf-compress"), Sequence: 1, SourceFile: "events-00000000000000000001.jsonl", LogicalBytes: 1234, EventCount: 3, SHA256: strings.Repeat("a", 64), State: obs.StateSealed}
	require.NoError(t, s.RegisterCompression(ctx, seg, true))
	require.NoError(t, s.RegisterCompression(ctx, seg, true))
	task, err := s.Claim(ctx, randomID(t, "slot"), 30, "compress")
	require.NoError(t, err)
	result := obs.LocalRepresentation{Topology: seg.Topology, Sequence: 1, File: fmt.Sprintf("events-%020d-%s.zst", 1, seg.SHA256), PhysicalBytes: 120, SHA256: seg.SHA256}
	bad := task
	bad.LeaseToken = strings.Repeat("f", 48)
	require.ErrorIs(t, s.CompleteCompression(ctx, bad, result), obs.ErrStaleClaim)
	_, err = pool.Exec(ctx, `UPDATE observation_maintenance_tasks SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1`, task.ID)
	require.NoError(t, err)
	require.ErrorIs(t, s.CompleteCompression(ctx, task, result), obs.ErrStaleClaim)
	fresh, err := s.Claim(ctx, task.LeaseOwner, 30, "compress")
	require.NoError(t, err)
	require.NotEqual(t, task.LeaseToken, fresh.LeaseToken)
	wrong := result
	wrong.SHA256 = strings.Repeat("b", 64)
	wrong.File = fmt.Sprintf("events-%020d-%s.zst", 1, wrong.SHA256)
	require.ErrorIs(t, s.CompleteCompression(ctx, fresh, wrong), obs.ErrConflict)
	var state string
	require.NoError(t, pool.QueryRow(ctx, `SELECT state FROM observation_maintenance_tasks WHERE id=$1`, fresh.ID).Scan(&state))
	require.Equal(t, "leased", state)
	require.NoError(t, s.CompleteCompression(ctx, fresh, result))
	require.NoError(t, s.CompleteCompression(ctx, fresh, result))
	require.NoError(t, pool.QueryRow(ctx, `SELECT publication_state FROM observation_segment_catalog WHERE topology=$1`, seg.Topology).Scan(&state))
	require.Equal(t, "compressed", state)
	var count int
	require.NoError(t, pool.QueryRow(ctx, `SELECT count(*) FROM observation_local_representations WHERE topology=$1`, seg.Topology).Scan(&count))
	require.Equal(t, 1, count)
	require.NoError(t, s.RegisterCompression(ctx, seg, true))
	require.NoError(t, pool.QueryRow(ctx, `SELECT publication_state FROM observation_segment_catalog WHERE topology=$1`, seg.Topology).Scan(&state))
	require.Equal(t, "compressed", state)
	require.NoError(t, s.RegisterCompression(ctx, seg, false))
	recovered, err := s.Claim(ctx, fresh.LeaseOwner, 30, "compress")
	require.NoError(t, err)
	require.NotEqual(t, fresh.LeaseToken, recovered.LeaseToken)
	require.ErrorIs(t, s.CompleteCompression(ctx, fresh, result), obs.ErrStaleClaim)
	require.NoError(t, s.CompleteCompression(ctx, recovered, result))

}

func TestCompressionWorkerRecoversPublishedFilesBeforeDatabaseCompletion(t *testing.T) {
	pool := testPool(t)
	defer pool.Close()
	ctx := t.Context()
	store := postgres.NewObservationRetentionStore(pool)
	base, out := t.TempDir(), t.TempDir()
	topology := randomID(t, "cf-worker")
	writer := archive.NewWriter(base, 1024, 1)
	defer writer.Close()
	require.NoError(t, writer.Append(topology, `{"event":"committed"}`))
	_, err := writer.Seal(topology, 1)
	require.NoError(t, err)
	disk, err := observationcompression.OpenMaintenance(base, out, 64<<20)
	require.NoError(t, err)
	worker := obs.Worker{Store: store, Source: disk, Owner: randomID(t, "slot")}
	require.NoError(t, worker.Discover(ctx))
	first, err := store.Claim(ctx, worker.Owner, 30, "compress")
	require.NoError(t, err)
	rep, err := disk.Compress(ctx, first)
	require.NoError(t, err)
	// Published file exists, but a crash lost the task-completion transaction.
	require.NoError(t, disk.Close())
	_, err = pool.Exec(ctx, `UPDATE observation_maintenance_tasks SET lease_until=clock_timestamp()-interval '1 second' WHERE id=$1`, first.ID)
	require.NoError(t, err)
	recovered, err := observationcompression.OpenMaintenance(base, out, 64<<20)
	require.NoError(t, err)
	defer recovered.Close()
	worker.Source = recovered
	require.NoError(t, worker.Step(ctx))
	var state string
	require.NoError(t, pool.QueryRow(ctx, `SELECT state FROM observation_maintenance_tasks WHERE id=$1`, first.ID).Scan(&state))
	require.Equal(t, "complete", state)
	require.ErrorIs(t, store.CompleteCompression(ctx, first, rep), obs.ErrStaleClaim)
	// Missing derived output is reconciled; source bytes remain available.
	require.NoError(t, os.Remove(filepath.Join(out, topology, rep.File)))
	require.NoError(t, worker.Discover(ctx))
	require.NoError(t, worker.Step(ctx))
	_, err = os.Stat(filepath.Join(out, topology, rep.File))
	require.NoError(t, err)
	manifest, err := archive.Load(base, topology)
	require.NoError(t, err)
	records, err := archive.Read(base, topology, manifest.Segments[0], 0, 1024)
	require.NoError(t, err)
	require.Len(t, records, 1)
}

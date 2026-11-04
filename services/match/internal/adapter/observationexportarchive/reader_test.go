package observationexportarchive

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationcompression"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/observationexport"
	"github.com/stretchr/testify/require"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func TestExportSnapshotIgnoresLaterAppends(t *testing.T) {
	base := t.TempDir()
	w := observationarchive.NewWriter(base, 1024, 1)
	defer w.Close()
	require.NoError(t, w.Append("cf-a", `{"n":1}`))
	reader := NewReader(base)
	stream, e := reader.Open(t.Context(), "cf-a", nil, observationexport.Position{})
	require.NoError(t, e)
	snapshot := stream.Snapshot()
	first, e := stream.Next(t.Context())
	require.NoError(t, e)
	position := first.Next
	require.NoError(t, stream.Close())
	require.NoError(t, w.Append("cf-a", `{"n":2}`))
	resumed, e := reader.Open(t.Context(), "cf-a", &snapshot, position)
	require.NoError(t, e)
	defer resumed.Close()
	_, e = resumed.Next(t.Context())
	require.ErrorIs(t, e, io.EOF)
}
func TestExportRefusesHistoricalAndSymlinkTopology(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "observations", "cf-old")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "events-old.jsonl"), []byte("{}\n"), 0600))
	reader := NewReader(base)
	_, e := reader.Open(t.Context(), "cf-old", nil, observationexport.Position{})
	require.ErrorIs(t, e, observationexport.ErrUnsupported)
	require.NoError(t, os.Symlink(dir, filepath.Join(base, "observations", "cf-link")))
	_, e = reader.Open(t.Context(), "cf-link", nil, observationexport.Position{})
	require.Error(t, e)
}

func TestExportOldPrefixSurvivesSealAndNewSegment(t *testing.T) {
	base := t.TempDir()
	w := observationarchive.NewWriter(base, 1024, 1)
	defer w.Close()
	require.NoError(t, w.Append("cf-a", `{"n":1}`))
	reader := NewReader(base)
	stream, err := reader.Open(t.Context(), "cf-a", nil, observationexport.Position{})
	require.NoError(t, err)
	snapshot := stream.Snapshot()
	require.NoError(t, stream.Close())
	require.NoError(t, w.Append("cf-a", `{"n":2}`))
	seal, err := w.Seal("cf-a", 1)
	require.NoError(t, err)
	require.Greater(t, seal.Bytes, snapshot.TailBytes)
	require.NoError(t, w.Append("cf-a", `{"n":3}`))
	resumed, err := reader.Open(t.Context(), "cf-a", &snapshot, observationexport.Position{})
	require.NoError(t, err)
	defer resumed.Close()
	record, err := resumed.Next(t.Context())
	require.NoError(t, err)
	require.Contains(t, string(record.JSON), `"n":1`)
	_, err = resumed.Next(t.Context())
	require.ErrorIs(t, err, io.EOF)
	require.Equal(t, snapshot, resumed.Snapshot())
}

func TestExportContinuationSwitchesToCompressedRepresentation(t *testing.T) {
	base, compressed := t.TempDir(), t.TempDir()
	w := observationarchive.NewWriter(base, 4096, 1)
	defer w.Close()
	require.NoError(t, w.Append("cf-a", `{"n":1}`))
	require.NoError(t, w.Append("cf-a", `{"n":2}`))
	rawReader := NewReader(base)
	stream, err := rawReader.Open(t.Context(), "cf-a", nil, observationexport.Position{})
	require.NoError(t, err)
	first, err := stream.Next(t.Context())
	require.NoError(t, err)
	snapshot := stream.Snapshot()
	require.NoError(t, stream.Close())
	require.NoError(t, w.Append("cf-a", `{"later":true}`))
	seal, err := w.Seal("cf-a", 1)
	require.NoError(t, err)
	root, err := os.OpenRoot(filepath.Join(base, "observations", "cf-a"))
	require.NoError(t, err)
	defer root.Close()
	out := filepath.Join(compressed, "cf-a")
	require.NoError(t, os.Mkdir(out, 0700))
	rep, err := observationcompression.CompressSealedSegment(t.Context(), root, out, seal)
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(base, "observations", "cf-a", seal.File)))
	reader := NewReader(base).WithCompressedRoot(compressed)
	resumed, err := reader.Open(t.Context(), "cf-a", &snapshot, first.Next)
	require.NoError(t, err)
	defer resumed.Close()
	second, err := resumed.Next(t.Context())
	require.NoError(t, err)
	require.Contains(t, string(second.JSON), `"n":2`)
	_, err = resumed.Next(t.Context())
	require.ErrorIs(t, err, io.EOF)
	require.Equal(t, snapshot, resumed.Snapshot())
	require.NoError(t, os.Truncate(filepath.Join(out, rep.File), 1))
	_, err = reader.Open(t.Context(), "cf-a", &snapshot, first.Next)
	require.Error(t, err)
}

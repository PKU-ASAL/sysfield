package observationexportarchive

import (
	"github.com/pku-asal/cyberfield/internal/adapter/observationarchive"
	"github.com/pku-asal/cyberfield/internal/app/observationexport"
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

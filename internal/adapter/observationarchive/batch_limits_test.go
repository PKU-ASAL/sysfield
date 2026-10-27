package observationarchive

import (
	"fmt"
	"github.com/stretchr/testify/require"
	"os"
	"strings"
	"testing"
)

func TestBurstBatchPublishesAllRecordsWithOneDurabilityBarrier(t *testing.T) {
	base := t.TempDir()
	writer := NewWriter(base, 64<<20, 1)
	defer writer.Close()
	calls := 0
	writer.syncFile = func(f *os.File) error { calls++; return f.Sync() }
	lines := make([]string, MaxBatchRecords)
	for i := range lines {
		lines[i] = fmt.Sprintf(`{"process_exec":{"process":{"exec_id":"e%d","arguments":%q}}}`, i, strings.Repeat("x", 1024))
	}
	require.NoError(t, writer.AppendBatch("cf-burst", lines))
	require.Equal(t, 3, calls, "data, manifest, then publication directory must all sync")
	manifest, err := Load(base, "cf-burst")
	require.NoError(t, err)
	require.Len(t, manifest.Segments, 1)
	records, err := Read(base, "cf-burst", manifest.Segments[0], 0, MaxBatchBytes)
	require.NoError(t, err)
	require.Len(t, records, MaxBatchRecords)
	require.Error(t, writer.AppendBatch("cf-burst", append(lines, lines[0])))
}

package observationarchive

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestManifestOrdersRotationAndRestartAndPublishesStableIDs(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 1, 2)
	require.NoError(t, w.Append("cf-test", `{"process_exec":{}}`))
	require.NoError(t, w.Close())
	w = NewWriter(base, 1, 2)
	require.NoError(t, w.Append("cf-test", `{"process_exit":{}}`))
	require.NoError(t, w.Close())
	m, err := Load(base, "cf-test")
	require.NoError(t, err)
	require.Len(t, m.Segments, 2)
	require.Equal(t, uint64(1), m.Segments[0].Sequence)
	require.Equal(t, uint64(2), m.Segments[1].Sequence)
	var ids []string
	for _, s := range m.Segments {
		records, err := Read(base, "cf-test", s, 0, 256)
		require.NoError(t, err)
		require.Len(t, records, 1)
		var doc map[string]any
		require.NoError(t, json.Unmarshal([]byte(records[0].Line), &doc))
		id := doc["event_id"].(string)
		require.NotEmpty(t, id)
		ids = append(ids, id)
	}
	require.NotEqual(t, ids[0], ids[1])
}

func TestReaderCannotSeeUncommittedCompleteOrPartialTail(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 1024, 1)
	require.NoError(t, w.Append("cf-test", `{"process_exec":{}}`))
	require.NoError(t, w.Close())
	m, err := Load(base, "cf-test")
	require.NoError(t, err)
	s := m.Segments[0]
	f, err := os.OpenFile(filepath.Join(base, "observations", "cf-test", s.File), os.O_APPEND|os.O_WRONLY, 0600)
	require.NoError(t, err)
	_, err = f.WriteString("{\"process_exit\":{}}\n{\"partial\":")
	require.NoError(t, err)
	require.NoError(t, f.Close())
	records, err := Read(base, "cf-test", s, 0, 256)
	require.NoError(t, err)
	require.Len(t, records, 1)
	s.Bytes++
	_, err = Read(base, "cf-test", s, 0, 256)
	require.Error(t, err, "a published partial record is corruption")
}

func TestManifestRejectsReorderedDuplicateAndEscapingSegments(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "observations", "cf-test")
	require.NoError(t, os.MkdirAll(dir, 0700))
	for _, text := range []string{`{"version":1,"segments":[{"sequence":2,"file":"events-00000000000000000002.jsonl","bytes":1},{"sequence":1,"file":"events-00000000000000000001.jsonl","bytes":1}]}`, `{"version":1,"segments":[{"sequence":1,"file":"../outside","bytes":1}]}`} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(text), 0600))
		_, err := Load(base, "cf-test")
		require.Error(t, err)
	}
}

func TestRestartDoesNotReuseUnpublishedSegmentName(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "observations", "cf-test")
	require.NoError(t, os.MkdirAll(dir, 0700))
	orphan := filepath.Join(dir, "events-00000000000000000001.jsonl")
	require.NoError(t, os.WriteFile(orphan, []byte("uncommitted"), 0600))
	w := NewWriter(base, 1024, 1)
	defer w.Close()
	require.NoError(t, w.Append("cf-test", `{"process_exit":{}}`))
	m, e := Load(base, "cf-test")
	require.NoError(t, e)
	require.Equal(t, uint64(2), m.Segments[0].Sequence)
	b, e := os.ReadFile(orphan)
	require.NoError(t, e)
	require.Equal(t, "uncommitted", string(b))
}
func TestWriterBoundsOpenFilesAndRejectsSymlink(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 1024, 1)
	defer w.Close()
	require.NoError(t, w.Append("cf-a", `{}`))
	require.NoError(t, w.Append("cf-b", `{}`))
	require.Len(t, w.files, 1)
	require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(base, "observations", "cf-evil")))
	require.Error(t, w.Append("cf-evil", `{}`))
}

func TestInvalidEventCannotPoisonNextAppend(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 1024, 1)
	defer w.Close()
	require.Error(t, w.Append("cf-test", "null"))
	require.NoError(t, w.Append("cf-test", `{"process_exec":{}}`))
	m, e := Load(base, "cf-test")
	require.NoError(t, e)
	require.Len(t, m.Segments, 1)
}

func TestReaderRejectsSymlinkAndMalformedWatermarks(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "observations", "cf-test")
	require.NoError(t, os.MkdirAll(dir, 0700))
	outside := filepath.Join(t.TempDir(), "events")
	require.NoError(t, os.WriteFile(outside, []byte("{}\n"), 0600))
	name := "events-00000000000000000001.jsonl"
	require.NoError(t, os.Symlink(outside, filepath.Join(dir, name)))
	_, e := Read(base, "cf-test", Segment{Sequence: 1, File: name, Bytes: 3}, 0, 1024)
	require.Error(t, e)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"version":1,"segments":[{"sequence":1,"file":"events-1.jsonl","bytes":0}]}`), 0600))
	_, e = Load(base, "cf-test")
	require.Error(t, e)
}

func TestQuotaIncludesRetainedLegacyAndOrphanAndNeverDeletes(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "observations", "cf-old")
	require.NoError(t, os.MkdirAll(dir, 0700))
	for _, name := range []string{"events.jsonl", "events-00000000000000000007.jsonl"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte("{}\n"), 0600))
	}
	w := NewWriter(base, 1024, 1)
	w.SetTotalLimit(6)
	defer w.Close()
	require.ErrorContains(t, w.Append("cf-new", `{}`), "quota")
	for _, name := range []string{"events.jsonl", "events-00000000000000000007.jsonl"} {
		b, e := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, e)
		require.Equal(t, "{}\n", string(b))
	}
}

func TestBatchSyncGatePublishesOnlyWholeBatch(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 1<<20, 1)
	defer w.Close()
	require.NoError(t, w.Append("cf-test", `{}`))
	entered := make(chan struct{})
	release := make(chan struct{})
	count := 0
	w.syncFile = func(f *os.File) error {
		count++
		if count == 1 {
			close(entered)
			<-release
		}
		return f.Sync()
	}
	done := make(chan error, 1)
	go func() { done <- w.AppendBatch("cf-test", []string{`{"n":1}`, `{"n":2}`, `{"n":3}`}) }()
	<-entered
	m, e := Load(base, "cf-test")
	require.NoError(t, e)
	records, e := Read(base, "cf-test", m.Segments[0], 0, 1<<20)
	require.NoError(t, e)
	require.Len(t, records, 1)
	close(release)
	require.NoError(t, <-done)
	require.Equal(t, 3, count, "one file, manifest and directory sync per batch")
	m, e = Load(base, "cf-test")
	require.NoError(t, e)
	records, e = Read(base, "cf-test", m.Segments[0], 0, 1<<20)
	require.NoError(t, e)
	require.Len(t, records, 4)
	require.NotEqual(t, records[1].ID, records[2].ID)
}
func TestBatchFailedSyncDoesNotPublishAndRetryUsesNewSegment(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 1<<20, 1)
	defer w.Close()
	require.NoError(t, w.Append("cf-test", `{}`))
	w.syncFile = func(*os.File) error { return os.ErrPermission }
	require.Error(t, w.AppendBatch("cf-test", []string{`{"n":1}`, `{"n":2}`}))
	m, e := Load(base, "cf-test")
	require.NoError(t, e)
	old := m.Segments[0]
	w.syncFile = (*os.File).Sync
	require.NoError(t, w.Append("cf-test", `{"n":3}`))
	m, e = Load(base, "cf-test")
	require.NoError(t, e)
	require.Len(t, m.Segments, 2)
	require.Equal(t, old, m.Segments[0])
}

func TestReaderCompletesVisibleManifestDirectoryDurability(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 1<<20, 1)
	defer w.Close()
	entered, release := make(chan struct{}), make(chan struct{})
	w.syncFile = func(f *os.File) error {
		st, e := f.Stat()
		if e != nil {
			return e
		}
		if st.IsDir() {
			close(entered)
			<-release
		}
		return f.Sync()
	}
	done := make(chan error, 1)
	go func() { done <- w.Append("cf-test", `{"n":1}`) }()
	<-entered
	calls := 0
	m, e := load(base, "cf-test", func(path string) error {
		calls++
		require.Equal(t, filepath.Join(base, "observations", "cf-test"), path)
		return syncDirectory(path)
	})
	require.NoError(t, e)
	require.Equal(t, 1, calls)
	require.Len(t, m.Segments, 1)
	_, e = load(base, "cf-test", func(string) error { return os.ErrPermission })
	require.Error(t, e, "visible rename is not enough when reader cannot establish durability")
	close(release)
	require.NoError(t, <-done)
}

func TestReaderCanCommitOlderAppendOnlyManifestDuringNextPublication(t *testing.T) {
	base := t.TempDir()
	w := NewWriter(base, 1<<20, 1)
	defer w.Close()
	require.NoError(t, w.Append("cf-test", `{"n":1}`))
	old, e := load(base, "cf-test", func(path string) error {
		require.NoError(t, w.Append("cf-test", `{"n":2}`))
		return syncDirectory(path)
	})
	require.NoError(t, e)
	records, e := Read(base, "cf-test", old.Segments[0], 0, 1<<20)
	require.NoError(t, e)
	require.Len(t, records, 1)
	next, e := Load(base, "cf-test")
	require.NoError(t, e)
	require.Greater(t, next.Segments[0].Bytes, old.Segments[0].Bytes)
}

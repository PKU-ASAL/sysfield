package main

import (
	"context"
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationcompression"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestReplaySurvivesFailureAndRestartWithoutAdvancingCheckpoint(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "observations", "cf-own")
	require.NoError(t, os.MkdirAll(dir, 0700))
	file := filepath.Join(dir, "events-00000000000000000001.jsonl")
	line := "{\"time\":\"2026-09-01T00:00:00Z\",\"process_exec\":{\"process\":{\"arguments\":\"marker\"}}}\n"
	require.NoError(t, writeReplayFixture(file, []byte(line), 0600))
	fail := true
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if fail {
			w.WriteHeader(503)
			return
		}
		var p lokiPush
		require.NoError(t, json.NewDecoder(r.Body).Decode(&p))
		require.Equal(t, "cf-own", p.Streams[0].Stream["topology"])
		require.Equal(t, "1788220800000000000", p.Streams[0].Values[0][0])
		w.WriteHeader(204)
	}))
	defer server.Close()
	replay := newReplay(base, server.URL)
	require.Error(t, replay.pass())
	fail = false
	replay = newReplay(base, server.URL)
	require.NoError(t, replay.pass())
	require.Equal(t, 2, calls)
	replay = newReplay(base, server.URL)
	require.NoError(t, replay.pass())
	require.Equal(t, 2, calls)
	require.NoError(t, writeReplayFixture(file, []byte(line+line), 0600))
	require.NoError(t, replay.pass())
	require.Equal(t, 3, calls)
}

func TestReplayUsesResolvedMatchTenant(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "observations", "cf-own")
	require.NoError(t, os.MkdirAll(dir, 0700))
	file := filepath.Join(dir, "events-00000000000000000001.jsonl")
	require.NoError(t, writeReplayFixture(file, []byte("{\"time\":\"2026-09-01T00:00:00Z\",\"process_exec\":{}}\n"), 0600))
	registry := newTenantRegistry()
	registry.set("cf-own", "match-group-1")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "match-group-1", r.Header.Get("X-Scope-OrgID"))
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	replay := newReplay(base, server.URL, registry)
	require.NoError(t, replay.pass())
}

func TestReplayIgnoresPartialTailAndRejectsCorruptCheckpoint(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "observations", "cf-test")
	require.NoError(t, os.MkdirAll(dir, 0700))
	file := filepath.Join(dir, "events-00000000000000000001.jsonl")
	require.NoError(t, writeReplayFixture(file, []byte("{\"partial\":"), 0600))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("partial line sent") }))
	defer server.Close()
	replay := newReplay(base, server.URL)
	require.NoError(t, replay.pass())
	require.NoError(t, os.WriteFile(file+".loki-offset", []byte("bad"), 0600))
	require.Error(t, replay.pass())
}

func TestSegmentNamesNeverChangeAcrossRotation(t *testing.T) {
	r := newRouter(t.TempDir())
	defer r.closeFiles()
	r.maxBytes = 8
	require.NoError(t, r.append("cf-test", `{"value":"first"}`))
	before, _ := filepath.Glob(filepath.Join(r.base, "observations", "cf-test", "events*.jsonl"))
	require.NoError(t, r.append("cf-test", `{"value":"second"}`))
	_, err := os.Stat(before[0])
	require.NoError(t, err, "checkpoint identity must survive rotation")
}

func TestMissingTimestampRemainsStableWhenSegmentGrows(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "observations", "cf-own")
	require.NoError(t, os.MkdirAll(dir, 0700))
	file := filepath.Join(dir, "events-00000000000000000001.jsonl")
	line := "{\"process_exec\":{\"process\":{\"arguments\":\"marker\"}}}\n"
	require.NoError(t, writeReplayFixture(file, []byte(line), 0600))
	var timestamps []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p lokiPush
		require.NoError(t, json.NewDecoder(r.Body).Decode(&p))
		timestamps = append(timestamps, p.Streams[0].Values[0][0])
		w.WriteHeader(503)
	}))
	defer server.Close()
	require.Error(t, newReplay(base, server.URL).pass())
	require.NoError(t, writeReplayFixture(file, []byte(line+line), 0600))
	require.Error(t, newReplay(base, server.URL).pass())
	require.Equal(t, timestamps[0], timestamps[1])
}

func TestReplayReadsOnlyAfterArchiveDurabilityBarrier(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "observations", "cf-own")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, writeReplayFixture(filepath.Join(dir, "events-00000000000000000001.jsonl"), []byte("{\"time\":\"2026-09-01T00:00:00Z\",\"process_exec\":{}}\n"), 0600))
	called := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called <- struct{}{}; w.WriteHeader(204) }))
	defer server.Close()
	replay := newReplay(base, server.URL)
	var lock sync.Mutex
	replay.archiveLock = &lock
	lock.Lock()
	done := make(chan error, 1)
	go func() { done <- replay.pass() }()
	select {
	case <-called:
		t.Fatal("sent while writer still syncing")
	case <-time.After(20 * time.Millisecond):
	}
	lock.Unlock()
	require.NoError(t, <-done)
	select {
	case <-called:
	default:
		t.Fatal("never delivered")
	}
}

func TestLokiCannotReadUnpublishedTail(t *testing.T) {
	r := newRouter(t.TempDir())
	require.NoError(t, r.append("cf-own", `{"process_exec":{}}`))
	r.closeFiles()
	files, e := filepath.Glob(filepath.Join(r.base, "observations", "cf-own", "events*.jsonl"))
	require.NoError(t, e)
	f, e := os.OpenFile(files[0], os.O_APPEND|os.O_WRONLY, 0600)
	require.NoError(t, e)
	_, e = f.WriteString("{\"process_exit\":{}}\n")
	require.NoError(t, e)
	require.NoError(t, f.Close())
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p lokiPush
		require.NoError(t, json.NewDecoder(r.Body).Decode(&p))
		for _, s := range p.Streams {
			count += len(s.Values)
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	require.NoError(t, newReplay(r.base, server.URL).pass())
	require.Equal(t, 1, count)
}

func TestReplayDrainsBacklogBeforeIdleWait(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "observations", "cf-test")
	require.NoError(t, os.MkdirAll(dir, 0700))
	require.NoError(t, writeReplayFixture(filepath.Join(dir, "events-00000000000000000001.jsonl"), []byte(strings.Repeat("{\"process_exec\":{}}\n", 600)), 0600))
	delivered := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var p lokiPush
		require.NoError(t, json.NewDecoder(req.Body).Decode(&p))
		for _, s := range p.Streams {
			delivered += len(s.Values)
		}
		w.WriteHeader(204)
	}))
	defer server.Close()
	r := newReplay(base, server.URL)
	waits := 0
	r.wait = func(ctx context.Context, delay time.Duration) bool {
		waits++
		require.Equal(t, 600, delivered, "backlog must drain before idle sleep")
		require.Equal(t, time.Second, delay)
		return false
	}
	r.run(context.Background())
	require.Equal(t, 1, waits)
}
func TestReplayErrorBackoffNeverSpinsOrExceedsCap(t *testing.T) {
	r := newReplay(t.TempDir(), "http://unused")
	require.NoError(t, os.WriteFile(filepath.Join(r.base, "observations"), []byte("not a directory"), 0600))
	var delays []time.Duration
	r.wait = func(ctx context.Context, delay time.Duration) bool {
		delays = append(delays, delay)
		return len(delays) < 8
	}
	r.run(context.Background())
	require.Equal(t, []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second}, delays)
}

func TestReplayStoresProgressOutsideReadOnlySource(t *testing.T) {
	base, state := t.TempDir(), t.TempDir()
	writer := observationarchive.NewWriter(base, 1<<20, 1)
	defer writer.Close()
	require.NoError(t, writer.Append("cf-own", `{"time":"2026-10-07T00:00:00Z","process_exec":{}}`))
	manifest, err := observationarchive.Load(base, "cf-own")
	require.NoError(t, err)
	source := filepath.Join(base, "observations", "cf-own", manifest.Segments[0].File)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	defer server.Close()
	replay := newReplay(base, server.URL)
	replay.stateDir = state
	require.NoError(t, replay.pass())
	require.NoFileExists(t, source+".loki-offset")
	require.FileExists(t, filepath.Join(state, "cf-own", manifest.Segments[0].File+".loki-offset"))
}

func TestReplayImportsHistoricalAcknowledgementWithoutWritingSource(t *testing.T) {
	base, state := t.TempDir(), t.TempDir()
	dir := filepath.Join(base, "observations", "cf-own")
	require.NoError(t, os.MkdirAll(dir, 0700))
	source := filepath.Join(dir, "events-00000000000000000001.jsonl")
	line := "{\"process_exec\":{}}\n"
	require.NoError(t, writeReplayFixture(source, []byte(line), 0600))
	require.NoError(t, os.WriteFile(source+".loki-time", []byte("123\n"), 0600))
	require.NoError(t, os.WriteFile(source+".loki-offset", []byte(strconv.Itoa(len(line))+"\n"), 0600))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("acknowledged source must not replay") }))
	defer server.Close()
	replay := newReplay(base, server.URL)
	replay.stateDir = state
	require.NoError(t, replay.pass())
	offset, err := os.ReadFile(filepath.Join(state, "cf-own", "events-00000000000000000001.jsonl.loki-offset"))
	require.NoError(t, err)
	require.Equal(t, strings.TrimSpace(strconv.Itoa(len(line))), strings.TrimSpace(string(offset)))
	timestamp, err := os.ReadFile(filepath.Join(state, "cf-own", "events-00000000000000000001.jsonl.loki-time"))
	require.NoError(t, err)
	require.Equal(t, "123", strings.TrimSpace(string(timestamp)))
}

// Fixtures explicitly publish the newline-complete prefix, matching the
// canonical writer. Partial tails remain physically present but uncommitted.
func writeReplayFixture(path string, raw []byte, mode os.FileMode) error {
	if err := os.WriteFile(path, raw, mode); err != nil {
		return err
	}
	committed := strings.LastIndexByte(string(raw), '\n') + 1
	manifest := observationarchive.Manifest{Version: 1, Segments: []observationarchive.Segment{{Sequence: 1, File: filepath.Base(path), Bytes: int64(committed)}}}
	encoded, err := json.Marshal(manifest)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(filepath.Dir(path), "manifest.json"), encoded, 0600)
}

func TestReplayCompressedBytesPreserveCheckpointAndTimestamp(t *testing.T) {
	base, state, compressed := t.TempDir(), t.TempDir(), t.TempDir()
	w := observationarchive.NewWriter(base, 4096, 1)
	defer w.Close()
	require.NoError(t, w.Append("cf-own", `{"process_exec":{}}`))
	seal, err := w.Seal("cf-own", 1)
	require.NoError(t, err)
	root, err := os.OpenRoot(filepath.Join(base, "observations", "cf-own"))
	require.NoError(t, err)
	defer root.Close()
	out := filepath.Join(compressed, "cf-own")
	require.NoError(t, os.Mkdir(out, 0700))
	rep, err := observationcompression.CompressSealedSegment(t.Context(), root, out, seal)
	require.NoError(t, err)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; w.WriteHeader(204) }))
	defer server.Close()
	replay := newReplay(base, server.URL)
	replay.stateDir = state
	replay.compressedRoot = compressed
	require.NoError(t, os.Truncate(filepath.Join(out, rep.File), 1))
	require.Error(t, replay.pass())
	require.Zero(t, calls)
	require.NoFileExists(t, filepath.Join(state, "cf-own", seal.File+".loki-offset"))
	require.NoError(t, os.Remove(filepath.Join(out, rep.File)))
	_, err = observationcompression.CompressSealedSegment(t.Context(), root, out, seal)
	require.NoError(t, err)
	require.NoError(t, replay.pass())
	require.Equal(t, 1, calls)
	require.NoError(t, replay.pass())
	require.Equal(t, 1, calls)
}

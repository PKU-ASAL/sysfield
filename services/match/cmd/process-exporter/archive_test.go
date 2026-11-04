package main

import (
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationcompression"
	"github.com/stretchr/testify/require"
	"os"
	"path/filepath"
	"testing"
)

func TestStoppedExporterReplaysExecExitAndRestoresLiveSnapshot(t *testing.T) {
	base := t.TempDir()
	w := observationarchive.NewWriter(base, 1, 1)
	defer w.Close()
	top := "cf-camp-team-abcdef12-g0"
	require.NoError(t, w.Append(top, `{"process_exec":{"process":{"exec_id":"e1","binary":"/bin/java"}}}`))
	c, e := newArchiveConsumer(base, filepath.Join(base, "state.json"), newLiveness(), testConfig)
	require.NoError(t, e)
	require.NoError(t, c.pass())
	require.Len(t, c.live.alive, 1)
	restarted, e := newArchiveConsumer(base, filepath.Join(base, "state.json"), newLiveness(), testConfig)
	require.NoError(t, e)
	require.Len(t, restarted.live.alive, 1)
	require.NoError(t, w.Append(top, `{"process_exit":{"process":{"exec_id":"e1","binary":"/bin/java"}}}`))
	require.NoError(t, restarted.pass())
	require.Empty(t, restarted.live.alive)
	require.NoError(t, restarted.pass())
	require.Empty(t, restarted.live.alive)
}
func testConfig(string) (slaConfig, error) {
	return slaConfig{Internal: []internalService{{Service: "java", Process: process{Binary: "java"}}}}, nil
}
func TestSLAUnavailableCannotAdvanceArchiveCursor(t *testing.T) {
	base := t.TempDir()
	w := observationarchive.NewWriter(base, 1024, 1)
	defer w.Close()
	require.NoError(t, w.Append("cf-c-t-abcdef12-g0", `{"process_exec":{"process":{"exec_id":"e1","binary":"java"}}}`))
	c, e := newArchiveConsumer(base, filepath.Join(base, "state.json"), newLiveness(), func(string) (slaConfig, error) { return slaConfig{}, errors.New("unavailable") })
	require.NoError(t, e)
	require.Error(t, c.pass())
	require.Empty(t, c.state.Offsets)
	c.config = testConfig
	require.NoError(t, c.pass())
	require.Len(t, c.live.alive, 1)
}
func TestFailedCheckpointLeavesStateAndCursorTogether(t *testing.T) {
	base := t.TempDir()
	w := observationarchive.NewWriter(base, 1024, 1)
	defer w.Close()
	require.NoError(t, w.Append("cf-c-t-abcdef12-g0", `{"process_exec":{"process":{"exec_id":"e1","binary":"java"}}}`))
	c, e := newArchiveConsumer(base, filepath.Join(base, "missing", "state.json"), newLiveness(), testConfig)
	require.NoError(t, e)
	require.Error(t, c.pass())
	require.Empty(t, c.live.alive)
	require.Empty(t, c.state.Offsets)
}

func TestProcessConsumerReadsVerifiedCompressedEvents(t *testing.T) {
	base, compressed := t.TempDir(), t.TempDir()
	top := "cf-c-t-abcdef12-g0"
	w := observationarchive.NewWriter(base, 4096, 1)
	defer w.Close()
	require.NoError(t, w.Append(top, `{"process_exec":{"process":{"exec_id":"one","binary":"java"}}}`))
	seal, err := w.Seal(top, 1)
	require.NoError(t, err)
	root, err := os.OpenRoot(filepath.Join(base, "observations", top))
	require.NoError(t, err)
	defer root.Close()
	out := filepath.Join(compressed, top)
	require.NoError(t, os.Mkdir(out, 0700))
	_, err = observationcompression.CompressSealedSegment(t.Context(), root, out, seal)
	require.NoError(t, err)
	require.NoError(t, os.Remove(filepath.Join(base, "observations", top, seal.File)))
	consumer, err := newArchiveConsumer(base, filepath.Join(base, "state.json"), newLiveness(), testConfig)
	require.NoError(t, err)
	consumer.compressedRoot = compressed
	require.NoError(t, consumer.pass())
	require.Len(t, consumer.live.alive, 1)
	require.NoError(t, consumer.pass())
	require.Len(t, consumer.live.alive, 1)
}

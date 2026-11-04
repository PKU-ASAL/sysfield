package main

import (
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/observationarchive"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestProcessSLASeparatesSameBinaryNodesAndRetainsOverlappingServices(t *testing.T) {
	cfg := slaConfig{Internal: []internalService{
		{Service: "db-a", Node: "a", Process: process{Binary: "mysqld"}},
		{Service: "db-a-alias", Node: "a", Process: process{Binary: "mysqld"}},
		{Service: "db-b", Node: "b", Process: process{Binary: "mysqld"}},
	}}
	live := newLiveness()
	var p procInfo
	require.NoError(t, json.Unmarshal([]byte(`{"exec_id":"exec-a","binary":"/usr/sbin/mysqld","sysfield_node":"a"}`), &p))
	live.observe("cf-test", cfg, true, p)
	w := httptest.NewRecorder()
	live.metrics(w, &http.Request{})
	require.Contains(t, w.Body.String(), `node="a",service="db-a"} 1`)
	require.Contains(t, w.Body.String(), `node="a",service="db-a-alias"} 1`)
	require.Contains(t, w.Body.String(), `node="b",service="db-b"} 0`)
	require.NoError(t, json.Unmarshal([]byte(`{"exec_id":"exec-b","binary":"mysqld","sysfield_node":"b"}`), &p))
	live.observe("cf-test", cfg, true, p)
	// Exit may lack the original arguments: exec identity, not a new match,
	// removes all associations for exactly this process and topology.
	live.observe("cf-test", cfg, false, procInfo{ExecID: "exec-a"})
	w = httptest.NewRecorder()
	live.metrics(w, &http.Request{})
	require.Contains(t, w.Body.String(), `node="a",service="db-a"} 0`)
	require.Contains(t, w.Body.String(), `node="a",service="db-a-alias"} 0`)
	require.Contains(t, w.Body.String(), `node="b",service="db-b"} 1`)
}
func TestProcessSLADoesNotAttributeUnknownNodeToEveryMatchingBinary(t *testing.T) {
	live := newLiveness()
	cfg := slaConfig{Internal: []internalService{{Service: "db", Node: "db", Process: process{Binary: "mysqld"}}}}
	live.observe("cf-test", cfg, true, procInfo{ExecID: "unattributed", Binary: "mysqld"})
	w := httptest.NewRecorder()
	live.metrics(w, &http.Request{})
	require.NotContains(t, w.Body.String(), `service="db"} 1`)
}

func TestProcessSnapshotRestoresAllServicesOfOneExecAndConsumesExit(t *testing.T) {
	base := t.TempDir()
	top := "cf-c-t-abcdef12-g0"
	writer := observationarchive.NewWriter(base, 4096, 1)
	defer writer.Close()
	cfg := slaConfig{Internal: []internalService{
		{Service: "db", Node: "db", Process: process{Binary: "mysqld"}},
		{Service: "db-alias", Node: "db", Process: process{Binary: "mysqld"}},
	}}
	configuration := func(string) (slaConfig, error) { return cfg, nil }
	require.NoError(t, writer.Append(top, `{"process_exec":{"process":{"exec_id":"db-exec","binary":"/usr/sbin/mysqld","sysfield_node":"db"}}}`))
	path := filepath.Join(base, "state.json")
	consumer, err := newArchiveConsumer(base, path, newLiveness(), configuration)
	require.NoError(t, err)
	require.NoError(t, consumer.pass())
	require.Equal(t, 4, consumer.state.Version)
	require.Len(t, consumer.state.Alive, 2)
	restored, err := newArchiveConsumer(base, path, newLiveness(), configuration)
	require.NoError(t, err)
	require.Equal(t, consumer.state.Offsets, restored.state.Offsets)
	require.Len(t, restored.live.alive[processIdentity{top, "db-exec"}], 2)
	require.NoError(t, writer.Append(top, `{"process_exit":{"process":{"exec_id":"db-exec"}}}`))
	require.NoError(t, restored.pass())
	require.Empty(t, restored.live.alive)
	again, err := newArchiveConsumer(base, path, newLiveness(), configuration)
	require.NoError(t, err)
	require.Empty(t, again.live.alive)
}

func TestProcessV1SnapshotUpgradeNeverResetsDeliveryOffsets(t *testing.T) {
	base := t.TempDir()
	path := filepath.Join(base, "state.json")
	offsets := map[string]int64{"cf-c-t-abcdef12-g0/events-00000000000000000001.jsonl": 12345}
	require.NoError(t, saveSnapshot(path, processSnapshot{Version: 1, Offsets: offsets}))
	consumer, err := newArchiveConsumer(base, path, newLiveness(), testConfig)
	require.NoError(t, err)
	require.Equal(t, offsets, consumer.state.Offsets)
}

func TestDaemonForkActivityAndTerminalIdentitySurviveExporterRestart(t *testing.T) {
	base := t.TempDir()
	top := "cf-c-t-abcdef12-g0"
	path := filepath.Join(base, "state.json")
	w := observationarchive.NewWriter(base, 64<<20, 1)
	defer w.Close()
	configuration := func(string) (slaConfig, error) {
		return slaConfig{Internal: []internalService{{Service: "php-fpm", Node: "portal", Process: process{Binary: "php-fpm"}}}}, nil
	}
	for _, line := range []string{
		`{"process_exec":{"process":{"exec_id":"launcher","binary":"/usr/local/sbin/php-fpm","sysfield_node":"portal","arguments":"-D"}}}`,
		`{"process_exit":{"process":{"exec_id":"launcher"}}}`,
		`{"process_kprobe":{"process":{"exec_id":"daemon-child","binary":"/usr/local/sbin/php-fpm","sysfield_node":"portal"},"parent":{"exec_id":"launcher"},"function_name":"security_file_open"}}`,
	} {
		require.NoError(t, w.Append(top, line))
	}
	c, err := newArchiveConsumer(base, path, newLiveness(), configuration)
	require.NoError(t, err)
	require.NoError(t, c.pass())
	require.Contains(t, c.live.alive, processIdentity{top, "daemon-child"})
	require.NotContains(t, c.live.alive, processIdentity{top, "launcher"})
	c, err = newArchiveConsumer(base, path, newLiveness(), configuration)
	require.NoError(t, err)
	require.NoError(t, w.Append(top, `{"process_exit":{"process":{"exec_id":"daemon-child"}}}`))
	require.NoError(t, c.pass())
	require.Empty(t, c.live.alive)
	// Delayed kernel activity after the terminal record cannot revive that exec ID.
	require.NoError(t, w.Append(top, `{"process_kprobe":{"process":{"exec_id":"daemon-child","binary":"php-fpm","sysfield_node":"portal"}}}`))
	require.NoError(t, c.pass())
	require.Empty(t, c.live.alive)
	c, err = newArchiveConsumer(base, path, newLiveness(), configuration)
	require.NoError(t, err)
	require.Empty(t, c.live.alive)
	require.True(t, c.live.exited[processIdentity{top, "daemon-child"}])
}

func TestLifecycleCapacityFailureIsExplicitAndNeverEvictsTerminalEvidence(t *testing.T) {
	l := newLiveness()
	l.maxExited = 1
	cfg := slaConfig{Internal: []internalService{{Service: "php", Node: "portal", Process: process{Binary: "php-fpm"}}}}
	require.NoError(t, l.observe("cf-test", cfg, false, procInfo{ExecID: "one", Binary: "php-fpm"}))
	require.Error(t, l.observe("cf-test", cfg, false, procInfo{ExecID: "two", Binary: "php-fpm"}))
	require.Len(t, l.exited, 1)
	require.True(t, l.exited[processIdentity{"cf-test", "one"}])
}

func TestForkInheritedImageIsReplacedWithoutAnExitAndSurvivesRestart(t *testing.T) {
	base := t.TempDir()
	top := "cf-native-image-abcdef12-g0"
	writer := observationarchive.NewWriter(base, 1<<20, 1)
	defer writer.Close()
	cfg := slaConfig{Internal: []internalService{{Service: "jenkins", Node: "jenkins", Process: process{Binary: "java"}}}}
	config := func(string) (slaConfig, error) { return cfg, nil }
	emit := func(kind, id, binary string, pid int, started string) {
		p := procInfo{ExecID: id, Node: "jenkins", Binary: binary, PID: pid, StartTime: started}
		raw, err := json.Marshal(map[string]any{kind: map[string]any{"process": p}})
		require.NoError(t, err)
		require.NoError(t, writer.Append(top, string(raw)))
	}
	state := filepath.Join(base, "state.json")
	emit("process_exec", "parent", "java", 10, "2026-10-19T08:00:00Z")
	emit("process_kprobe", "fork-java", "java", 20, "2026-10-19T08:01:00Z")
	c, err := newArchiveConsumer(base, state, newLiveness(), config)
	require.NoError(t, err)
	require.NoError(t, c.pass())
	require.Len(t, c.live.alive, 2)
	// Native L3 evidence: inherited java -> jspawnhelper -> git, with only git EXIT.
	emit("process_exec", "helper", "jspawnhelper", 20, "2026-10-19T08:01:00.001Z")
	c, err = newArchiveConsumer(base, state, newLiveness(), config)
	require.NoError(t, err)
	require.NoError(t, c.pass())
	require.Len(t, c.live.alive, 1)
	require.True(t, c.live.exited[processIdentity{top, "fork-java"}])
	emit("process_exec", "git", "git", 20, "2026-10-19T08:01:00.002Z")
	emit("process_exit", "git", "git", 20, "2026-10-19T08:01:00.002Z")
	emit("process_exit", "parent", "java", 10, "2026-10-19T08:00:00Z")
	require.NoError(t, c.pass())
	require.Empty(t, c.live.alive)
	oldOffsets := c.state.Offsets
	c, err = newArchiveConsumer(base, state, newLiveness(), config)
	require.NoError(t, err)
	require.Equal(t, oldOffsets, c.state.Offsets)
	emit("process_kprobe", "fork-java", "java", 20, "2026-10-19T08:01:00Z")
	emit("process_kprobe", "delayed-other-image", "java", 20, "2026-10-19T08:01:00.001Z")
	require.NoError(t, c.pass())
	require.Empty(t, c.live.alive)
	// A genuinely newer daemon using the same PID is still admitted.
	emit("process_kprobe", "new-daemon", "java", 20, "2026-10-19T08:02:00Z")
	require.NoError(t, c.pass())
	require.Len(t, c.live.alive, 1)
	emit("process_exit", "new-daemon", "java", 20, "2026-10-19T08:02:00Z")
	require.NoError(t, c.pass())
	require.Empty(t, c.live.alive)
	require.Equal(t, 4, c.state.Version)
}

func TestProcessImageCapacityFailsWithoutEvictingEpochEvidence(t *testing.T) {
	l := newLiveness()
	l.maxExited = 1
	cfg := slaConfig{Internal: []internalService{{Service: "daemon", Process: process{Binary: "daemon"}}}}
	require.NoError(t, l.observe("cf-test", cfg, true, procInfo{ExecID: "first", Binary: "daemon", PID: 1, StartTime: "2026-10-19T00:00:00Z"}))
	require.ErrorContains(t, l.observe("cf-test", cfg, true, procInfo{ExecID: "second", Binary: "daemon", PID: 2, StartTime: "2026-10-19T00:00:00Z"}), "process image capacity")
	require.Len(t, l.images, 1)
	require.Contains(t, l.alive, processIdentity{"cf-test", "first"})
	require.NotContains(t, l.alive, processIdentity{"cf-test", "second"})
}

func TestReadLegacyNodeAttributionWithoutRewritingEvidence(t *testing.T) {
	for _, raw := range []string{`{"exec_id":"x","cyberfield_node":"db"}`, `{"exec_id":"x","sysfield_node":"db"}`, `{"exec_id":"x","sysfield_node":"db","cyberfield_node":"db"}`} {
		var p procInfo
		require.NoError(t, json.Unmarshal([]byte(raw), &p))
		require.Equal(t, "db", p.Node)
	}
	var p procInfo
	require.Error(t, json.Unmarshal([]byte(`{"sysfield_node":"db","cyberfield_node":"other"}`), &p))
}

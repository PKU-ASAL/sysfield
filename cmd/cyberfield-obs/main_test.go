package main

import (
	"github.com/pku-asal/cyberfield/internal/adapter/observationarchive"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestContainerIDExtractsFromTetragonEvent pins the container-id extraction,
// which must tolerate Tetragon's field-name variation across versions (docker
// on plain Docker, container_id on Kubernetes, cid in some exporters).
func TestContainerIDExtractsFromTetragonEvent(t *testing.T) {
	cases := []struct {
		name string
		line string
		want string
	}{
		{"process.docker", `{"process_exec":{"process":{"docker":"abc123def4567890"}}}`, "abc123def4567890"},
		{"process.container_id", `{"process_exec":{"process":{"container_id":"0123456789abcdef"}}}`, "0123456789abcdef"},
		{"nested under arbitrary key", `{"foo":{"bar":{"docker":"cafebabecafebabe"}}}`, ""},
		{"non-hex value ignored", `{"process_exec":{"process":{"docker":"not-hex-value"}}}`, ""},
		{"short id ignored", `{"process_exec":{"process":{"docker":"abcd"}}}`, ""},
		{"no container", `{"process_exec":{"process":{}}}`, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, containerID(c.line))
		})
	}
}

// TestEventTypeIsStableForEventsCarryingMetadata pins the reason eventType
// cannot just take "whatever key comes first": Tetragon events carry envelope
// fields (node_name, cluster_name) beside their type, and Go map iteration order
// is random, so the old implementation returned process_exec or node_name for
// the same line from run to run — corrupting both the event_type label and the
// Loki stream key.
func TestEventTypeIsStableForEventsCarryingMetadata(t *testing.T) {
	line := `{"process_exec":{"process":{"docker":"abc123def4567890"}},"node_name":"node-1","time":"2026-01-02T03:04:05Z"}`
	for i := 0; i < 1000; i++ {
		require.Equal(t, "process_exec", eventType(line), "iteration %d", i)
	}
}

func TestEventTypeCases(t *testing.T) {
	cases := []struct{ name, line, want string }{
		{"plain event", `{"process_exec":{}}`, "process_exec"},
		{"all envelope fields", `{"time":"t","node_name":"n","cluster_name":"c"}`, "unknown"},
		{"no keys", `{}`, "unknown"},
		{"malformed json", `not json`, "unknown"},
		{"event plus an unknown envelope field", `{"process_exec":{},"some_future_metadata":1}`, "unknown"},
		{"kprobe with metadata", `{"process_kprobe":{},"time":"t","node_name":"n"}`, "process_kprobe"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.want, eventType(c.line))
		})
	}
}

// TestTopologyForUsesCacheAndEmpty pins the two docker-inspect-free paths:
// an empty id resolves to "" (dropped downstream) and a cached id never reaches
// the docker subprocess.
func TestTopologyForUsesCacheAndEmpty(t *testing.T) {
	r := newRouter(t.TempDir())
	require.Equal(t, "", r.topologyFor(""))

	r.cache["known-id"] = "cf-multi4-team-a-g0"
	require.Equal(t, "cf-multi4-team-a-g0", r.topologyFor("known-id"))
}

// TestAppendIsKeyedByTopologyOnly pins the archive layout: raw events are filed
// under the topology, the only identity the stream carries. A topology whose team
// id contains no "team-" separator — the common case, since team ids are arbitrary
// identifiers — must land in exactly the same place as one that does.
func TestAppendIsKeyedByTopologyOnly(t *testing.T) {
	for _, topology := range []string{
		"cf-multi4-team-a-g0",                      // team id happens to start with team-
		"cf-test-kickoff-1-2401112011-8595aa47-g0", // and this one does not
	} {
		r := newRouter(t.TempDir())

		require.NoError(t, r.append(topology, `{"a":1}`))
		require.NoError(t, r.append(topology, `{"a":2}`))

		got, err := readSegments(r.base, topology)
		require.NoError(t, err, topology)
		require.Contains(t, string(got), `"a":1`)
		require.Contains(t, string(got), `"a":2`)
		require.Contains(t, string(got), `"event_id":`)

		// No campaign-level directory is invented from the name.
		entries, err := os.ReadDir(r.base)
		require.NoError(t, err)
		require.Equal(t, []string{"observations"}, names(entries))
	}
}

func names(entries []os.DirEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// TestRunStreamsStdinToRoutedFiles exercises the full pipeline: an event whose
// container id resolves to no topology is dropped (host noise, not stored), and
// a cached container id routes to its topology directory without reaching the
// docker subprocess.
func TestRunStreamsStdinToRoutedFiles(t *testing.T) {
	r := newRouter(t.TempDir())
	// Pre-seed the cache so a known id routes on the docker-inspect-free path.
	r.cache["0123456789abcdef"] = "cf-l1-team-a-g0"

	in := strings.NewReader(
		"{\"process_exec\":{\"process\":{\"docker\":\"\"}}}\n" +
			"{\"process_exec\":{\"process\":{\"docker\":\"0123456789abcdef\"}}}\n")

	require.NoError(t, r.run(in))

	// The empty-docker event (no topology) is dropped, not stored in unknown/.
	_, err := os.Stat(filepath.Join(r.base, "observations", "unknown"))
	require.True(t, os.IsNotExist(err))

	got, err := readSegments(r.base, "cf-l1-team-a-g0")
	require.NoError(t, err)
	require.Contains(t, string(got), `"docker":"0123456789abcdef"`)
	require.Contains(t, string(got), `"event_id":`)
}

// TestRunDropsNonCfTopology pins the cf- prefix filter: a topology that resolves
// but lacks the cf- prefix (sysbox's own sandbox examples) is dropped, not stored.
func TestRunDropsNonCfTopology(t *testing.T) {
	r := newRouter(t.TempDir())
	r.cache["0123456789abcdef"] = "sandbox-d517e2f98c1746c8"

	in := strings.NewReader(`{"process_exec":{"process":{"docker":"0123456789abcdef"}}}` + "\n")

	require.NoError(t, r.run(in))

	_, err := os.Stat(filepath.Join(r.base, "observations", "sandbox-d517e2f98c1746c8"))
	require.True(t, os.IsNotExist(err), "non-cf topology must be dropped, not stored")
}

func TestSubjectIgnoresParentAndRandomContainerOrPID(t *testing.T) {
	line := `{"process_exec":{"process":{"docker":"0123456789abcdef","pid":42},"parent":{"docker":"fedcba9876543210","pid":99}}}`
	require.Equal(t, "0123456789abcdef", containerID(line))
	require.Equal(t, "42", processPID(line))
	require.Empty(t, containerID(`{"random":{"docker":"abcdefabcdefabcd"}}`))
	require.Empty(t, processPID(`{"process_exec":{"parent":{"pid":99}}}`))
}

func TestPIDFallbackRequiresSubjectNamespaceIdentity(t *testing.T) {
	proc := t.TempDir()
	t.Setenv("CYBERFIELD_HOST_PROC", proc)
	require.NoError(t, os.MkdirAll(filepath.Join(proc, "42", "ns"), 0700))
	require.NoError(t, os.Symlink("pid:[98765]", filepath.Join(proc, "42", "ns", "pid")))
	id := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	require.NoError(t, os.WriteFile(filepath.Join(proc, "42", "cgroup"), []byte("0::/system.slice/docker-"+id+".scope\n"), 0600))
	r := newRouter(t.TempDir())
	r.cache[id] = "cf-owned"
	require.Empty(t, r.topologyForPID(`{"process_exec":{"process":{"pid":42,"namespaces":{"pid":{"inum":12345}}}}}`), "same numeric PID from another namespace must not match")
	require.Empty(t, r.topologyForPID(`{"process_exec":{"process":{"pid":42}}}`), "missing namespace is not authority")
	require.Equal(t, "cf-owned", r.topologyForPID(`{"process_exec":{"process":{"pid":42,"namespaces":{"pid":{"inum":98765}}}}}`))
	require.NoError(t, os.Remove(filepath.Join(proc, "42", "ns", "pid")))
	require.Empty(t, r.topologyForPID(`{"process_exit":{"process":{"pid":42,"namespaces":{"pid":{"inum":98765}}}}}`), "dead PID cannot be guessed")
}

func TestRouterFlushesContinuousStreamBeforeEOF(t *testing.T) {
	r := newRouter(t.TempDir())
	r.cache["0123456789abcdef"] = "cf-test"
	pr, pw := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- r.run(pr) }()
	line := `{"process_exec":{"process":{"docker":"0123456789abcdef"}}}` + "\n"
	_, e := pw.Write([]byte(line))
	require.NoError(t, e)
	require.Eventually(t, func() bool {
		m, e := observationarchive.Load(r.base, "cf-test")
		return e == nil && len(m.Segments) > 0 && m.Segments[0].Bytes > 0
	}, time.Second, 10*time.Millisecond)
	require.NoError(t, pw.Close())
	require.NoError(t, <-done)
}

func TestAuthoritativeUnlabelledLookupIsCachedButErrorRetries(t *testing.T) {
	r := newRouter(t.TempDir())
	calls := 0
	r.lookup = func(string) (string, error) { calls++; return "", nil }
	require.Empty(t, r.topologyFor("unlabelled"))
	require.Empty(t, r.topologyFor("unlabelled"))
	require.Equal(t, 1, calls)
	r.lookup = func(string) (string, error) { calls++; return "", os.ErrPermission }
	require.Empty(t, r.topologyFor("transient"))
	require.Empty(t, r.topologyFor("transient"))
	require.Equal(t, 3, calls)
}

func TestDockerMissingObjectIsAuthoritativeOnly(t *testing.T) {
	require.True(t, missingDockerObject([]byte("Error: No such object: abc\n")))
	for _, s := range []string{"permission denied", "Cannot connect to the Docker daemon", "context deadline exceeded", "Error response from daemon: network unavailable"} {
		require.False(t, missingDockerObject([]byte(s)))
	}
}
func TestParsedSubjectKeepsAttributionAndRejectsAmbiguity(t *testing.T) {
	p := parseSubject(`{"time":"t","process_kprobe":{"process":{"pid":42,"docker":"0123456789abcdef","namespaces":{"pid":{"inum":98765}}},"parent":{"docker":"abcdefabcdefabcd"}}}`)
	require.Equal(t, "0123456789abcdef", p.container())
	require.Equal(t, int64(42), p.PID)
	require.Equal(t, uint64(98765), p.Namespaces.PID.Inum)
	require.Nil(t, parseSubject(`{"process_exec":{},"unknown":{}}`))
}
func BenchmarkSubjectHostNoise(b *testing.B) {
	line := `{"time":"2026-10-07T12:00:00Z","node_name":"host","process_kprobe":{"process":{"exec_id":"host:123:456","pid":42,"binary":"/usr/bin/dockerd","arguments":"--host=unix:///var/run/docker.sock","namespaces":{"pid":{"inum":4026531836}}},"function_name":"security_file_open","args":[{"file_arg":{"path":"/var/lib/docker/overlay2/example/merged/etc/hosts"}}]}}`
	b.ReportAllocs()
	for b.Loop() {
		_ = parseSubject(line)
	}
}

func TestAbsentDockerContainerInspectionRunsOnce(t *testing.T) {
	bin := t.TempDir()
	counter := filepath.Join(bin, "calls")
	script := "#!/bin/sh\necho call >> '" + counter + "'\necho 'Error: No such container: missing' >&2\nexit 1\n"
	require.NoError(t, os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0700))
	t.Setenv("PATH", bin)
	r := newRouter(t.TempDir())
	require.Empty(t, r.topologyFor("0123456789abcdef"))
	require.Empty(t, r.topologyFor("0123456789abcdef"))
	data, e := os.ReadFile(counter)
	require.NoError(t, e)
	require.Equal(t, "call\n", string(data))
}

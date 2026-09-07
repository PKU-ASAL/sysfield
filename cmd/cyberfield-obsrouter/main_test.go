package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		{"nested under arbitrary key", `{"foo":{"bar":{"docker":"cafebabecafebabe"}}}`, "cafebabecafebabe"},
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

// TestTopologyForUsesCacheAndEmpty pins the two docker-inspect-free paths:
// an empty id resolves to "" (dropped downstream) and a cached id never reaches
// the docker subprocess.
func TestTopologyForUsesCacheAndEmpty(t *testing.T) {
	r := newRouter(t.TempDir())
	require.Equal(t, "", r.topologyFor(""))

	r.cache["known-id"] = "cf-multi4-team-a-g0"
	require.Equal(t, "cf-multi4-team-a-g0", r.topologyFor("known-id"))
}

// TestAppendRoutesToTopologyDir pins the router's core contract: each raw event
// line lands in <base>/<topology>/events.jsonl.
func TestAppendRoutesToTopologyDir(t *testing.T) {
	r := newRouter(t.TempDir())

	require.NoError(t, r.append("cf-multi4-team-a-g0", `{"a":1}`))
	require.NoError(t, r.append("cf-multi4-team-a-g0", `{"a":2}`))

	got, err := os.ReadFile(filepath.Join(r.base, "cf-multi4-team-a-g0", "events.jsonl"))
	require.NoError(t, err)
	require.Equal(t, "{\"a\":1}\n{\"a\":2}\n", string(got))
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
	_, err := os.Stat(filepath.Join(r.base, "unknown"))
	require.True(t, os.IsNotExist(err))

	got, err := os.ReadFile(filepath.Join(r.base, "cf-l1-team-a-g0", "events.jsonl"))
	require.NoError(t, err)
	require.Equal(t, "{\"process_exec\":{\"process\":{\"docker\":\"0123456789abcdef\"}}}\n", string(got))
}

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

// TestCampaignDir pins the campaign-directory derivation from a topology name:
// the substring between "cf-" and the first "-team-" separator, with a fallback
// to the whole topology name when the separator is absent.
func TestCampaignDir(t *testing.T) {
	cases := []struct{ topology, want string }{
		{"cf-l1-team-a-958ca3fc-g0", "l1"},
		{"cf-sc-l1-struts2-team-b-14503ab7-g2", "sc-l1-struts2"},
		{"cf-multi4-team-a-g0", "multi4"},
		{"cf-noteamseparator", "cf-noteamseparator"}, // fallback: no -team-
	}
	for _, c := range cases {
		require.Equal(t, c.want, campaignDir(c.topology))
	}
}

// TestAppendRoutesToCampaignDir pins the router's core contract: each raw event
// line lands in <base>/<campaign>/observations/<topology>/events.jsonl.
func TestAppendRoutesToCampaignDir(t *testing.T) {
	r := newRouter(t.TempDir())

	require.NoError(t, r.append("cf-multi4-team-a-g0", `{"a":1}`))
	require.NoError(t, r.append("cf-multi4-team-a-g0", `{"a":2}`))

	got, err := os.ReadFile(filepath.Join(r.base, "multi4", "observations", "cf-multi4-team-a-g0", "events.jsonl"))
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

	require.NoError(t, r.run(in, nil))

	// The empty-docker event (no topology) is dropped, not stored in unknown/.
	_, err := os.Stat(filepath.Join(r.base, "unknown"))
	require.True(t, os.IsNotExist(err))

	got, err := os.ReadFile(filepath.Join(r.base, "l1", "observations", "cf-l1-team-a-g0", "events.jsonl"))
	require.NoError(t, err)
	require.Equal(t, "{\"process_exec\":{\"process\":{\"docker\":\"0123456789abcdef\"}}}\n", string(got))
}

// TestRunDropsNonCfTopology pins the cf- prefix filter: a topology that resolves
// but lacks the cf- prefix (sysbox's own sandbox examples) is dropped, not stored.
func TestRunDropsNonCfTopology(t *testing.T) {
	r := newRouter(t.TempDir())
	r.cache["0123456789abcdef"] = "sandbox-d517e2f98c1746c8"

	in := strings.NewReader(`{"process_exec":{"process":{"docker":"0123456789abcdef"}}}` + "\n")

	require.NoError(t, r.run(in, nil))

	_, err := os.Stat(filepath.Join(r.base, "sandbox-d517e2f98c1746c8"))
	require.True(t, os.IsNotExist(err), "non-cf topology must be dropped, not stored")
}

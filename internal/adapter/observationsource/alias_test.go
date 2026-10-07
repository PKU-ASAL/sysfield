package observationsource

import (
	"fmt"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVerifiedAliasCachesOnlySameSubjectNamespace(t *testing.T) {
	proc := t.TempDir()
	t.Setenv("CYBERFIELD_HOST_PROC", proc)
	for _, pid := range []string{"42", "77"} {
		require.NoError(t, os.MkdirAll(filepath.Join(proc, pid, "ns"), 0700))
		require.NoError(t, os.Symlink("pid:[123]", filepath.Join(proc, pid, "ns", "pid")))
	}
	id := strings.Repeat("a", 64)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		fmt.Fprintf(w, `{"Id":%q,"Config":{"Labels":{"sysbox.topology":"cf-test"}},"State":{"Pid":77}}`, id)
	}))
	defer server.Close()
	original := dockerHTTP
	dockerHTTP = &http.Client{Transport: routeDockerToTest{server.Client().Transport, server.URL}}
	defer func() { dockerHTTP = original }()
	r := newRouter(t.TempDir())
	subject := &eventProcess{Docker: id[:28], PID: 42}
	subject.Namespaces.PID.Inum = 123
	require.Equal(t, "cf-test", r.topologyForSubject(subject))
	require.Equal(t, "cf-test", r.topologyForSubject(subject))
	require.Equal(t, 1, calls)
	subject.Namespaces.PID.Inum = 999
	require.Equal(t, "cf-test", r.topologyForSubject(subject))
	require.Equal(t, "cf-test", r.topologyForSubject(subject))
	require.Equal(t, 3, calls, "mismatched namespace must keep authoritative lookup and never cache")
}

func TestRealTetragonNamespaceFieldIsRequiredForAlias(t *testing.T) {
	subject := parseSubject(`{"process_exec":{"process":{"docker":"0123456789abcdef0123456789abcde","pid":42,"ns":{"pid":{"inum":4026535987}}}}}`)
	require.NotNil(t, subject)
	require.Equal(t, uint64(4026535987), subject.Namespaces.PID.Inum)
	unknown := parseSubject(`{"process_exec":{"process":{"docker":"0123456789abcdef0123456789abcde","pid":42,"namespaces":{"pid":{"inum":4026535987}}}}}`)
	require.NotNil(t, unknown)
	require.Zero(t, unknown.Namespaces.PID.Inum, "an unrecognized envelope must never establish namespace cache authority")
}

func TestTransientLookupNeverCachesAndAliasExpiryAndCapacityAreBounded(t *testing.T) {
	proc := t.TempDir()
	t.Setenv("CYBERFIELD_HOST_PROC", proc)
	require.NoError(t, os.MkdirAll(filepath.Join(proc, "42", "ns"), 0700))
	require.NoError(t, os.Symlink("pid:[123]", filepath.Join(proc, "42", "ns", "pid")))
	id := strings.Repeat("c", 64)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			http.Error(w, "temporary", 503)
			return
		}
		fmt.Fprintf(w, `{"Id":%q,"Config":{"Labels":{"sysbox.topology":"cf-test"}},"State":{"Pid":42}}`, id)
	}))
	defer server.Close()
	original := dockerHTTP
	dockerHTTP = &http.Client{Transport: routeDockerToTest{server.Client().Transport, server.URL}}
	defer func() { dockerHTTP = original }()
	r := newRouter(t.TempDir())
	subject := parseSubject(`{"process_exec":{"process":{"docker":"` + id[:31] + `","pid":42,"ns":{"pid":{"inum":123}}}}}`)
	require.Empty(t, r.topologyForSubject(subject))
	require.Empty(t, r.aliases)
	require.Equal(t, "cf-test", r.topologyForSubject(subject))
	require.Equal(t, "cf-test", r.topologyForSubject(subject))
	require.Equal(t, 2, calls)
	key := aliasKey{id[:31], 123}
	entry := r.aliases[key]
	entry.expires = time.Now().Add(-time.Second)
	r.aliases[key] = entry
	for i := 0; i < aliasLimit; i++ {
		r.aliases[aliasKey{fmt.Sprintf("other-%d", i), 456}] = aliasEntry{expires: time.Now().Add(time.Hour)}
	}
	require.Equal(t, "cf-test", r.topologyForSubject(subject))
	require.Equal(t, 3, calls)
	require.LessOrEqual(t, len(r.aliases), aliasLimit)
}

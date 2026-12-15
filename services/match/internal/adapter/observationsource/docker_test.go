package observationsource

import (
	"context"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDockerResolutionRequiresExactCanonicalIdentity(t *testing.T) {
	id := strings.Repeat("a", 64)
	for _, tc := range []struct {
		body   string
		status int
		ok     bool
	}{
		{`{"Id":"` + id + `","Config":{"Labels":{"sysbox.topology":"cf-test"}},"State":{"Pid":42}}`, 200, true},
		{`{"Id":"` + strings.Repeat("b", 64) + `","Config":{"Labels":{"sysbox.topology":"cf-test"}},"State":{"Pid":42}}`, 200, false},
		{`{}`, 503, false}, {`{}`, 404, true},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.status)
			_, _ = w.Write([]byte(tc.body))
		}))
		_, _, err := inspectContainer(context.Background(), server.Client(), server.URL, id)
		if tc.ok {
			require.NoError(t, err)
		} else {
			require.Error(t, err)
		}
		server.Close()
	}
}

func TestVerifiedFullContainerOwnershipSurvivesSensorRestart(t *testing.T) {
	r := newRouter(t.TempDir())
	id := strings.Repeat("a", 64)
	require.NoError(t, r.saveOwnership(ownershipRecord{ContainerID: id, Topology: "cf-test"}))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()
	original := dockerHTTP
	dockerHTTP = &http.Client{Transport: routeDockerToTest{server.Client().Transport, server.URL}}
	defer func() { dockerHTTP = original }()
	restarted := newRouter(r.base)
	topology, err := restarted.resolveDocker(id)
	require.NoError(t, err)
	require.Equal(t, "cf-test", topology, "late exits use previously verified immutable container identity")
}
func TestSourceAllowsOnlyOneArchiveWriter(t *testing.T) {
	base := t.TempDir()
	one, err := lockArchive(base)
	require.NoError(t, err)
	defer one.Close()
	_, err = lockArchive(base)
	require.Error(t, err)
}

func TestRepeatedShortIdentityDoesNotRepublishImmutableOwnership(t *testing.T) {
	full := strings.Repeat("a", 64)
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		_, _ = w.Write([]byte(`{"Id":"` + full + `","Config":{"Labels":{"sysbox.topology":"cf-test"}},"State":{"Pid":42}}`))
	}))
	defer server.Close()
	original := dockerHTTP
	dockerHTTP = &http.Client{Transport: routeDockerToTest{server.Client().Transport, server.URL}}
	defer func() { dockerHTTP = original }()
	router := newRouter(t.TempDir())
	_, err := router.resolveDocker(full[:28])
	require.NoError(t, err)
	path := filepath.Join(router.base, "source-ownership", full+".json")
	held, err := os.Open(path)
	require.NoError(t, err)
	defer held.Close()
	before, err := held.Stat()
	require.NoError(t, err)
	for range 4 {
		got, err := router.resolveDocker(full[:28])
		require.NoError(t, err)
		require.Equal(t, "cf-test", got)
	}
	after, err := os.Stat(path)
	require.NoError(t, err)
	require.True(t, os.SameFile(before, after), "repeated verified identity must not rename/fsync a new metadata inode")
	require.Equal(t, 5, calls, "short prefixes still require authoritative Docker resolution")
}

type routeDockerToTest struct {
	transport http.RoundTripper
	url       string
}

func (r routeDockerToTest) RoundTrip(req *http.Request) (*http.Response, error) {
	copy := req.Clone(req.Context())
	url, err := url.Parse(r.url)
	if err != nil {
		return nil, err
	}
	copy.URL.Scheme = url.Scheme
	copy.URL.Host = url.Host
	return r.transport.RoundTrip(copy)
}
func TestOwnershipConflictNeverOverwritesOriginalAttribution(t *testing.T) {
	router := newRouter(t.TempDir())
	full := strings.Repeat("b", 64)
	require.NoError(t, router.saveOwnership(ownershipRecord{ContainerID: full, Topology: "cf-original"}))
	require.Error(t, router.saveOwnership(ownershipRecord{ContainerID: full, Topology: "cf-other"}))
	got, err := router.loadOwnership(full)
	require.NoError(t, err)
	require.Equal(t, "cf-original", got.Topology)
}

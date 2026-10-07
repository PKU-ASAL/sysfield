package observationsource

import (
	"context"
	"github.com/stretchr/testify/require"
	"net/http"
	"net/http/httptest"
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
		{`{"Id":"` + id + `","Config":{"Labels":{"sysbox.topology":"cf-test"}}}`, 200, true},
		{`{"Id":"` + strings.Repeat("b", 64) + `","Config":{"Labels":{"sysbox.topology":"cf-test"}}}`, 200, false},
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
	require.NoError(t, r.saveOwnership(ownershipRecord{id, "cf-test"}))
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

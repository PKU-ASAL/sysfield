package sysbox

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

type releaseRoundTripper func(*http.Request) (*http.Response, error)

func (f releaseRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestReleaseAbsenceRequiresExplicitBoundCatalogEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, body      string
		status          int
		absent, failure bool
	}{
		{"gone", `{"name":"cf-a","has_hcl":false,"has_state":false,"status":{"phase":"gone"}}`, 200, true, false},
		{"existing", `{"name":"cf-a","has_hcl":false,"has_state":true,"status":{"phase":"ready"}}`, 200, false, false},
		{"placed", `{"name":"cf-a","has_hcl":false,"has_state":false,"placement_agent_id":"agent","status":{"phase":"unknown"}}`, 200, false, false},
		{"bare 404", ``, 404, false, true},
		{"wrong identity", `{"name":"cf-other","has_hcl":false,"has_state":false,"status":{"phase":"gone"}}`, 200, false, true},
		{"missing fields", `{"name":"cf-a","status":{"phase":"gone"}}`, 200, false, true},
		{"missing phase", `{"name":"cf-a","has_hcl":false,"has_state":false}`, 200, false, true},
		{"contradictory state", `{"name":"cf-a","has_hcl":false,"has_state":true,"status":{"phase":"gone"}}`, 200, false, true},
		{"active run", `{"name":"cf-a","has_hcl":false,"has_state":false,"active_run_id":"run","status":{"phase":"gone"}}`, 200, false, true},
		{"contradictory placement", `{"name":"cf-a","has_hcl":false,"has_state":false,"placement_agent_id":"agent","status":{"phase":"gone"}}`, 200, false, true},
		{"malformed", `{`, 200, false, true},
		{"unavailable", ``, 503, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, err := NewClient("http://catalog.invalid")
			require.NoError(t, err)
			client.http = &http.Client{Transport: releaseRoundTripper(func(r *http.Request) (*http.Response, error) {
				require.Equal(t, "/v1/topologies/cf-a", r.URL.Path)
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body)), Header: make(http.Header)}, nil
			})}
			observer, ok := any(client).(interface {
				ObserveReleaseAbsence(context.Context, string) (bool, error)
			})
			require.True(t, ok, "release absence needs an explicit evidence port")
			absent, err := observer.ObserveReleaseAbsence(context.Background(), "cf-a")
			require.Equal(t, tc.absent, absent)
			if tc.failure {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

package sysbox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/placement"
	"github.com/stretchr/testify/require"
)

func admissionServer(t *testing.T, status int, body string) (*Client, *http.Request, *map[string]any) {
	t.Helper()
	var seen http.Request
	var sent map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = *r.Clone(r.Context())
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &sent)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)
	client, err := NewClientWithToken(server.URL, "worker-token")
	require.NoError(t, err)
	return client, &seen, &sent
}

func TestTheRuntimeIsAskedAboutThisRevisionAndTheseInputsAndItsAnswerIsTaken(t *testing.T) {
	client, seen, sent := admissionServer(t, 200, `{"agent_id":"worker-a","decision":"fits","reason":"","required":{"cpu_millis":3000}}`)
	fits, err := client.AdmissionCheck(context.Background(), "cf-x-g0", "sha256:abc", map[string]string{"flag": "secret-value"})
	require.NoError(t, err)
	require.True(t, fits)
	require.Equal(t, http.MethodPost, seen.Method)
	require.Equal(t, "/v1/topologies/cf-x-g0/admission-check", seen.URL.Path)
	require.Equal(t, "Bearer worker-token", seen.Header.Get("Authorization"))
	require.Equal(t, "sha256:abc", (*sent)["revision"])
	require.Equal(t, map[string]any{"flag": "secret-value"}, (*sent)["inputs"], "the very inputs the Apply will carry")

	client, _, _ = admissionServer(t, 200, `{"decision":"insufficient","reason":"capacity_cpu_insufficient"}`)
	fits, err = client.AdmissionCheck(context.Background(), "cf-x-g0", "sha256:abc", nil)
	require.NoError(t, err, "a refusal is an answer, not an error")
	require.False(t, fits)
}

func TestEveryWayTheRuntimeCannotAnswerIsUnknownAndNeverARefusal(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"an older runtime without the route": {404, `{"error":"not found"}`},
		"not implemented by the store":       {501, `{}`},
		"no fresh inventory":                 {409, `{"error":"inventory_stale: agent worker-a"}`},
		"a bad request":                      {400, `{"error":"hcl"}`},
		"a server error":                     {500, `boom`},
		"not json":                           {200, `<html>`},
		"no decision":                        {200, `{}`},
		"an unknown decision":                {200, `{"decision":"maybe"}`},
	} {
		client, _, _ := admissionServer(t, tc.status, tc.body)
		_, err := client.AdmissionCheck(context.Background(), "cf-x-g0", "sha256:abc", nil)
		require.ErrorIs(t, err, ErrAdmissionUnknown, name)
	}
	client, err := NewClientWithToken("http://127.0.0.1:1", "t")
	require.NoError(t, err)
	_, err = client.AdmissionCheck(context.Background(), "cf-x-g0", "sha256:abc", nil)
	require.ErrorIs(t, err, ErrAdmissionUnknown, "an unreachable runtime")
}

// admittingHost is a fakeHost whose runtime can also say whether it would admit an environment.
type admittingHost struct {
	*fakeHost
	fits bool
	err  error
	got  []string
}

func (h *admittingHost) AdmissionCheck(_ context.Context, topology, revision string, _ map[string]string) (bool, error) {
	h.fakeHost.mu.Lock()
	defer h.fakeHost.mu.Unlock()
	h.got = append(h.got, topology+"@"+revision)
	return h.fits, h.err
}

func TestTheFleetPutsTheRuntimesAnswerInThePlacementFit(t *testing.T) {
	yes := &admittingHost{fakeHost: &fakeHost{}, fits: true}
	no := &admittingHost{fakeHost: &fakeHost{}}
	cannot := &admittingHost{fakeHost: &fakeHost{}, err: ErrAdmissionUnknown}
	plain := &fakeHost{} // a runtime with no admission check at all
	fleet, err := newFleet([]Worker{{Name: "worker-a", runtime: yes}, {Name: "worker-b", runtime: no}, {Name: "worker-c", runtime: cannot}, {Name: "worker-d", runtime: plain}})
	require.NoError(t, err)
	ctx := context.Background()
	require.Equal(t, placement.FitYes, fleet.Admit(ctx, "worker-a", "cf-x-g0", "sha256:r", nil))
	require.Equal(t, placement.FitNo, fleet.Admit(ctx, "worker-b", "cf-x-g0", "sha256:r", nil))
	require.Equal(t, placement.FitUnknown, fleet.Admit(ctx, "worker-c", "cf-x-g0", "sha256:r", nil), "a runtime that cannot say is not a refusal")
	require.Equal(t, placement.FitUnknown, fleet.Admit(ctx, "worker-d", "cf-x-g0", "sha256:r", nil))
	require.Equal(t, placement.FitUnknown, fleet.Admit(ctx, "worker-z", "cf-x-g0", "sha256:r", nil), "a worker that is not registered")
	require.Equal(t, []string{"cf-x-g0@sha256:r"}, yes.got)
	require.False(t, errors.Is(nil, ErrAdmissionUnknown))
}

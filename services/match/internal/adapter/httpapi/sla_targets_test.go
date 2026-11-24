package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/slatargets"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"github.com/stretchr/testify/require"
)

type targetsFake struct{ prefix string }

func (f *targetsFake) SLATargets(_ context.Context, prefix string) []slatargets.Worker {
	f.prefix = prefix
	return []slatargets.Worker{
		{Worker: "worker-a", Topologies: []slatargets.Topology{{Name: "cf-1-g0", Nodes: map[string]string{"web": "10.204.1.10"}}}},
		{Worker: "worker-b", Error: "list topologies: connection refused", Topologies: []slatargets.Topology{}},
	}
}

type tokenSet map[string]identity.Principal

func (t tokenSet) Authenticate(_ context.Context, raw string) (identity.Principal, error) {
	if p, ok := t[raw]; ok {
		return p, nil
	}
	return identity.Principal{}, identity.ErrUnauthenticated
}

func slaServer(fake *targetsFake) http.Handler {
	return New(Dependencies{SLATargets: fake, InternalTokens: tokenSet{
		"cf_internal_sampler":      {Kind: identity.Service, SubjectID: "samplers", TokenID: "internal:samplers", Scopes: []string{"scenario:read", "sla:targets:read"}},
		"cf_internal_scenarioonly": {Kind: identity.Service, SubjectID: "x", TokenID: "internal:x", Scopes: []string{"scenario:read"}},
		"cf_internal_observation":  {Kind: identity.Service, SubjectID: "observations", TokenID: "internal:observations", Scopes: []string{"observations:write"}},
	}})
}

func get(h http.Handler, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/v1/sla-targets", nil)
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestTheSLATargetsRouteAnswersTheSamplerWithEveryWorkersEnvironmentsAndErrors(t *testing.T) {
	fake := &targetsFake{}
	w := get(slaServer(fake), "cf_internal_sampler")
	require.Equal(t, http.StatusOK, w.Code, w.Body.String())
	require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
	var body struct {
		Workers []slatargets.Worker `json:"workers"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Workers, 2)
	require.Equal(t, "10.204.1.10", body.Workers[0].Topologies[0].Nodes["web"])
	require.Contains(t, body.Workers[1].Error, "connection refused", "one worker's failure is data, not an HTTP error")
	require.Equal(t, "cf-", fake.prefix)
}

func TestOnlyACredentialWithTheSLAScopeMayReadTheTargets(t *testing.T) {
	h := slaServer(&targetsFake{})
	require.Equal(t, http.StatusUnauthorized, get(h, "").Code)
	require.Equal(t, http.StatusUnauthorized, get(h, "cf_internal_wrong").Code)
	require.Equal(t, http.StatusForbidden, get(h, "cf_internal_scenarioonly").Code, "reading scenarios is not reading where environments answer")
	require.Equal(t, http.StatusForbidden, get(h, "cf_internal_observation").Code)
}

func TestWithoutAReaderTheRouteIsNotThere(t *testing.T) {
	h := New(Dependencies{InternalTokens: tokenSet{"cf_internal_sampler": {Kind: identity.Service, SubjectID: "samplers", TokenID: "t", Scopes: []string{"sla:targets:read"}}}})
	require.Equal(t, http.StatusNotFound, get(h, "cf_internal_sampler").Code)
}

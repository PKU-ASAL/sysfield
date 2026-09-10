package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"github.com/stretchr/testify/require"
)

// fakeScenarioReader is an in-memory stand-in for the scenario read path the
// SLA reverse-look-up and the scenario detail query depend on.
type fakeScenarioReader struct {
	revs  []scenario.Revision
	rev   scenario.Revision
	flags []campaign.FlagSpec
	err   error
}

func (f *fakeScenarioReader) ListScenarios(_ context.Context) ([]scenario.Revision, error) {
	return f.revs, f.err
}

func (f *fakeScenarioReader) GetScenario(_ context.Context, _ string) (scenario.Revision, []campaign.FlagSpec, error) {
	return f.rev, f.flags, f.err
}

func TestGetScenarioByShortReturnsSLA(t *testing.T) {
	revID := "sha256:abc123"
	short := campaign.ShortRevisionID(revID)
	reader := &fakeScenarioReader{revs: []scenario.Revision{
		{RevisionID: revID, Metadata: map[string]string{"sla": "sla:\n  external:\n    - service: web-http\n"}},
	}}
	srv := New(&fakeStore{}, &fakeObserver{}, reader, nil, nil, nil, nil, nil, nil, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/scenarios?short="+short, "")
	require.Equal(t, http.StatusOK, rec.Code)

	var result scenarioByShortResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	require.Equal(t, revID, result.RevisionID)
	require.Contains(t, result.SLA, "web-http")
}

func TestGetScenarioByShortNotFound(t *testing.T) {
	reader := &fakeScenarioReader{revs: []scenario.Revision{
		{RevisionID: "sha256:other", Metadata: map[string]string{}},
	}}
	srv := New(&fakeStore{}, &fakeObserver{}, reader, nil, nil, nil, nil, nil, nil, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/scenarios?short=deadbeef", "")
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestGetScenarioByShortRequiresParam(t *testing.T) {
	srv := New(&fakeStore{}, &fakeObserver{}, &fakeScenarioReader{}, nil, nil, nil, nil, nil, nil, nil)

	rec := doRequest(t, srv, http.MethodGet, "/v1/scenarios", "")
	require.Equal(t, http.StatusBadRequest, rec.Code)
}

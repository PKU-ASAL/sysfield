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
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: reader, Publisher: nil, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: nil})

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
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: reader, Publisher: nil, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: nil})

	rec := doRequest(t, srv, http.MethodGet, "/v1/scenarios?short=deadbeef", "")
	require.Equal(t, http.StatusNotFound, rec.Code)
}

func TestGetScenarioWithoutShortReturnsList(t *testing.T) {
	reader := &fakeScenarioReader{revs: []scenario.Revision{
		{RevisionID: "sha256:abc", Metadata: map[string]string{"name": "Struts2 RCE", "difficulty": "L1"}},
		{RevisionID: "sha256:def", Metadata: map[string]string{"name": "Redis 未授权", "difficulty": "L2"}},
	}}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: reader, Publisher: nil, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: nil})

	rec := doRequest(t, srv, http.MethodGet, "/v1/scenarios", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body scenarioList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Scenarios, 2)
	require.Equal(t, "sha256:abc", body.Scenarios[0].RevisionID)
	require.Equal(t, "Struts2 RCE", body.Scenarios[0].Name)
	require.Equal(t, "L1", body.Scenarios[0].Difficulty)
	require.Equal(t, "L2", body.Scenarios[1].Difficulty)
}

// TestGetScenarioWithoutShortDedupsToLatest pins the build form's dedup: a
// scenario re-published several times is content-addressed, so each publish
// appends a new revision; the list must show one entry per name, the latest.
func TestGetScenarioWithoutShortDedupsToLatest(t *testing.T) {
	reader := &fakeScenarioReader{revs: []scenario.Revision{
		{RevisionID: "sha256:old", Metadata: map[string]string{"name": "Struts2 RCE", "difficulty": "L1"}},
		{RevisionID: "sha256:newer", Metadata: map[string]string{"name": "Struts2 RCE", "difficulty": "L1"}},
		{RevisionID: "sha256:other", Metadata: map[string]string{"name": "Redis 未授权", "difficulty": "L2"}},
	}}
	srv := New(Dependencies{Campaigns: &fakeStore{}, Assignments: &fakeStore{}, Participants: &fakeStore{}, Codes: &fakeStore{}, Observer: &fakeObserver{}, Scenarios: reader, Publisher: nil, Builder: nil, Archiver: nil, Opener: nil, Resetter: nil, Access: nil, TeamTokens: nil, MasterKey: nil})

	rec := doRequest(t, srv, http.MethodGet, "/v1/scenarios", "")
	require.Equal(t, http.StatusOK, rec.Code)

	var body scenarioList
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Len(t, body.Scenarios, 2)
	require.Equal(t, "sha256:newer", body.Scenarios[0].RevisionID, "same-name revisions collapse to the latest")
	require.Equal(t, "sha256:other", body.Scenarios[1].RevisionID)
}

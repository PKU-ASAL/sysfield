package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

type scenarioEditBuilder struct {
	builder
	err      error
	id       string
	expected []string
	inputs   []buildcampaign.ScenarioInput
}

func (b *scenarioEditBuilder) UpdateScenarios(_ context.Context, id string, expected []string, inputs []buildcampaign.ScenarioInput) error {
	b.id, b.expected, b.inputs = id, expected, inputs
	return b.err
}
func TestUpdateCampaignScenarios(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{
		{nil, 200}, {buildcampaign.ErrInvalidCampaign, 400}, {campaign.ErrNotFound, 404}, {buildcampaign.ErrScenarioNotFound, 404}, {buildcampaign.ErrScenariosFrozen, 409},
	} {
		b := &scenarioEditBuilder{err: tc.err}
		r := httptest.NewRequest(http.MethodPut, "/v1/campaigns/camp/scenarios", strings.NewReader(`{"expected_revision_ids":["old"],"scenarios":[{"revision_id":"new","display_name":"新题"}]}`))
		r.SetPathValue("campaign_id", "camp")
		w := httptest.NewRecorder()
		(&Server{builder: b}).handleUpdateCampaignScenarios(w, r)
		require.Equal(t, tc.status, w.Code)
		require.Equal(t, "camp", b.id)
		require.Equal(t, []string{"old"}, b.expected)
		require.Equal(t, "new", b.inputs[0].RevisionID)
	}
}
func TestUpdateCampaignScenariosRequiresExpectedRoster(t *testing.T) {
	w := httptest.NewRecorder()
	(&Server{}).handleUpdateCampaignScenarios(w, httptest.NewRequest(http.MethodPut, "/", strings.NewReader(`{"scenarios":[]}`)))
	require.Equal(t, 400, w.Code)
}

type scenarioMutationBuilder struct {
	builder
	input buildcampaign.ScenarioChange
	err   error
}

func (b *scenarioMutationBuilder) ImportScenarios(_ context.Context, _ []byte, in buildcampaign.ScenarioChange) (buildcampaign.ScenarioChangeResult, error) {
	b.input = in
	return buildcampaign.ScenarioChangeResult{Version: 2, AssignmentIDs: []string{"a"}}, b.err
}
func (b *scenarioMutationBuilder) RetireScenario(_ context.Context, in buildcampaign.ScenarioChange) (buildcampaign.ScenarioChangeResult, error) {
	b.input = in
	return buildcampaign.ScenarioChangeResult{Version: 2, AssignmentIDs: []string{"a"}}, b.err
}
func TestScenarioMutationResponses(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
	}{
		{nil, 200}, {buildcampaign.ErrInvalidCampaign, 400}, {buildcampaign.ErrScenariosFrozen, 409}, {buildcampaign.ErrScenarioNotFound, 404},
		{&buildcampaign.ScenarioConflict{Message: "in use", Blockers: []buildcampaign.ScenarioBlocker{{MatchID: "m", AssignmentID: "a"}}}, 409},
	} {
		b := &scenarioMutationBuilder{err: tc.err}
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/", strings.NewReader(`{"expected_version":1,"idempotency_key":"remove","revision_id":"rev","policy":"keep"}`))
		r.SetPathValue("campaign_id", "camp")
		(&Server{builder: b}).handleRetireCampaignScenario(w, r)
		require.Equal(t, tc.status, w.Code)
		require.Equal(t, "camp", b.input.CampaignID)
		if _, ok := tc.err.(*buildcampaign.ScenarioConflict); ok {
			require.Contains(t, w.Body.String(), `"assignment_id":"a"`)
		}
	}
}
func TestScenarioMutationRejectsUnknownFields(t *testing.T) {
	w := httptest.NewRecorder()
	(&Server{builder: &scenarioMutationBuilder{}}).handleImportCampaignScenarios(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"payee":"other"}`)))
	require.Equal(t, 400, w.Code)
}

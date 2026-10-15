package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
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

package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

func TestCampaignDetailIncludesModeAndResetPolicy(t *testing.T) {
	srv := &Server{campaigns: packageCampaign{c: campaign.Campaign{
		ID: "camp", Mode: campaign.ModeAdversarial, ResetMax: 2,
	}}}
	request := httptest.NewRequest("GET", "/v1/campaigns/camp", nil)
	request.SetPathValue("campaign_id", "camp")
	response := httptest.NewRecorder()
	srv.handleGetCampaign(response, request)
	require.Equal(t, 200, response.Code)
	var body struct {
		Mode     string `json:"mode"`
		ResetMax int    `json:"reset_max"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Equal(t, "adversarial", body.Mode)
	require.Equal(t, 2, body.ResetMax)
}

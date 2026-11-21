package httpapi

import (
	"context"
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"net/http/httptest"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/campaignquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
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

type scenarioOrdinalReader struct {
	campaignquery.Reader
	detail campaignquery.Detail
}

func (s scenarioOrdinalReader) GetCampaignDetail(context.Context, string) (campaignquery.Detail, error) {
	return s.detail, nil
}

func TestCampaignDetailPreservesActiveAndRetiredScenarioOrdinals(t *testing.T) {
	server := &Server{campaigns: scenarioOrdinalReader{detail: campaignquery.Detail{
		Campaign:         campaign.Campaign{ID: "camp"},
		Scenarios:        []campaignquery.Scenario{{RevisionID: "active", DisplayName: "Current", Ordinal: 4}},
		RetiredScenarios: []campaignquery.Scenario{{RevisionID: "retired", DisplayName: "Cleaning", Ordinal: 2, CleanupState: "pending"}},
	}}}
	req := httptest.NewRequest("GET", "/v1/campaigns/camp", nil)
	req.SetPathValue("campaign_id", "camp")
	w := httptest.NewRecorder()
	server.handleGetCampaign(w, req)
	require.Equal(t, 200, w.Code)
	var body struct {
		Scenarios []struct {
			Ordinal int `json:"ordinal"`
		} `json:"scenarios"`
		RetiredScenarios []struct {
			Ordinal int `json:"ordinal"`
		} `json:"retired_scenarios"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &body))
	require.Len(t, body.Scenarios, 1)
	require.Equal(t, 4, body.Scenarios[0].Ordinal)
	require.Len(t, body.RetiredScenarios, 1)
	require.Equal(t, 2, body.RetiredScenarios[0].Ordinal)
}

func TestCampaignContactDetailsAreAdministratorOnly(t *testing.T) {
	server := &Server{campaigns: scenarioOrdinalReader{detail: campaignquery.Detail{Campaign: campaign.Campaign{ID: "camp"}, Teams: []campaignquery.Team{{ID: "team", Name: "Visible", Email: "private@example.com", UserID: "private-user", Activated: true}}}}}
	for _, admin := range []bool{false, true} {
		r := httptest.NewRequest("GET", "/", nil)
		r.SetPathValue("campaign_id", "camp")
		if admin {
			r = r.WithContext(authentication.WithPrincipal(r.Context(), identity.Principal{Kind: identity.User, SubjectID: "admin", Role: "admin"}))
		}
		w := httptest.NewRecorder()
		server.handleGetCampaign(w, r)
		require.Equal(t, 200, w.Code)
		if admin {
			require.Contains(t, w.Body.String(), "private@example.com")
		} else {
			require.NotContains(t, w.Body.String(), "private@example.com")
			require.NotContains(t, w.Body.String(), "private-user")
		}
	}
}

func TestCampaignTeamActivationStateVisibility(t *testing.T) {
	for _, role := range []string{"admin", "contestant"} {
		for _, activation := range []struct {
			name  string
			value bool
		}{{name: "unactivated", value: false}, {name: "activated", value: true}} {
			t.Run(role+"/"+activation.name, func(t *testing.T) {
				server := &Server{campaigns: scenarioOrdinalReader{detail: campaignquery.Detail{
					Campaign: campaign.Campaign{ID: "camp"},
					Teams: []campaignquery.Team{{
						ID: "team", Name: "Visible", Activated: activation.value,
					}},
				}}}
				request := httptest.NewRequest("GET", "/v1/campaigns/camp", nil)
				request.SetPathValue("campaign_id", "camp")
				request = request.WithContext(authentication.WithPrincipal(request.Context(), identity.Principal{
					Kind: identity.User, SubjectID: "viewer", Role: role,
				}))
				response := httptest.NewRecorder()
				server.handleGetCampaign(response, request)
				require.Equal(t, 200, response.Code)
				var body struct {
					Teams []map[string]json.RawMessage `json:"teams"`
				}
				require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
				require.Len(t, body.Teams, 1)
				if role != "admin" {
					require.NotContains(t, body.Teams[0], "activated")
					return
				}
				require.Contains(t, body.Teams[0], "activated")
				expected, err := json.Marshal(activation.value)
				require.NoError(t, err)
				require.JSONEq(t, string(expected), string(body.Teams[0]["activated"]))
			})
		}
	}
}

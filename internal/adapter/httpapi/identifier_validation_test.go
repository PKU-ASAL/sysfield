package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/app/matchgroups"
	"github.com/stretchr/testify/require"
)

type identifierTestBuilder struct {
	buildInput   buildcampaign.Input
	addErr       error
	addInput     buildcampaign.AddTeamInput
	pairingInput buildcampaign.PairingInput
}

func (b *identifierTestBuilder) Build(_ context.Context, _ []byte, input buildcampaign.Input) (buildcampaign.Result, error) {
	b.buildInput = input
	return buildcampaign.Result{CampaignID: "cf-0123456789abcdef"}, nil
}

func (b *identifierTestBuilder) AddTeam(_ context.Context, _ []byte, input buildcampaign.AddTeamInput) (buildcampaign.AddTeamResult, error) {
	b.addInput = input
	return buildcampaign.AddTeamResult{AssignmentCount: 2}, b.addErr
}

func TestBuildHandlerAllowsServerGeneratedCampaignID(t *testing.T) {
	builder := &identifierTestBuilder{}
	srv := &Server{builder: builder}
	body := map[string]any{
		"name":            "中文比赛",
		"scenarios":       []map[string]string{{"revision_id": "sha256:rev", "display_name": "L1"}},
		"window_open_at":  time.Date(2026, 9, 21, 1, 0, 0, 0, time.UTC),
		"window_close_at": time.Date(2026, 9, 21, 2, 0, 0, 0, time.UTC),
	}
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest(http.MethodPost, "/v1/campaigns", bytes.NewReader(raw))
	response := httptest.NewRecorder()

	srv.handleBuildCampaign(response, req)

	require.Equal(t, http.StatusCreated, response.Code)
	require.Empty(t, builder.buildInput.CampaignID)
}

func TestAddTeamHandlerReturnsBadRequestForInvalidTeamID(t *testing.T) {
	builder := &identifierTestBuilder{addErr: fmt.Errorf("%w: team id must use lowercase letters, digits, and hyphens", buildcampaign.ErrInvalidCampaign)}
	srv := &Server{builder: builder}
	req := httptest.NewRequest(http.MethodPost, "/v1/campaigns/cf-test/teams", bytes.NewReader([]byte(`{"team_id":"测试"}`)))
	req.SetPathValue("campaign_id", "cf-test")
	response := httptest.NewRecorder()

	srv.handleAddTeam(response, req)

	require.Equal(t, http.StatusBadRequest, response.Code)
}

func (b *identifierTestBuilder) CreatePairing(_ context.Context, _ []byte, input buildcampaign.PairingInput) (buildcampaign.PairingResult, error) {
	b.pairingInput = input
	return buildcampaign.PairingResult{MatchGroupID: "match-group-test", AssignmentIDs: []string{"asg-a", "asg-b"}}, nil
}

func TestCreatePairingHandlerAcceptsScenarioSelection(t *testing.T) {
	builder := &identifierTestBuilder{}
	srv := &Server{builder: builder}
	req := httptest.NewRequest(http.MethodPost, "/v1/campaigns/cf-test/match-groups", bytes.NewReader([]byte(`{"red_team_id":"red","blue_team_id":"blue","revision_ids":["rev-a","rev-b"]}`)))
	req.SetPathValue("campaign_id", "cf-test")
	response := httptest.NewRecorder()
	srv.handleCreatePairing(response, req)
	require.Equal(t, http.StatusCreated, response.Code)
	require.Equal(t, []string{"rev-a", "rev-b"}, builder.pairingInput.RevisionIDs)
	require.JSONEq(t, `{"match_group_id":"match-group-test","assignment_ids":["asg-a","asg-b"]}`, response.Body.String())
}

func TestInitializeExistingOffensiveMatchUsesItsTrustedRedTeam(t *testing.T) {
	builder := &identifierTestBuilder{}
	srv := &Server{builder: builder, matchGroups: matchGroupReaderStub{groups: []matchgroups.Group{{ID: "group-red", CampaignID: "cf-test", RedTeamID: "red"}}}}
	req := httptest.NewRequest(http.MethodPost, "/v1/campaigns/cf-test/match-groups/group-red/initialize", nil)
	req.SetPathValue("campaign_id", "cf-test")
	req.SetPathValue("match_group_id", "group-red")
	response := httptest.NewRecorder()
	srv.handleInitializeMatch(response, req)
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, "red", builder.addInput.TeamID)
	require.JSONEq(t, `{"assignment_count":2}`, response.Body.String())
}

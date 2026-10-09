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
	"github.com/stretchr/testify/require"
)

type identifierTestBuilder struct {
	buildInput buildcampaign.Input
	addErr     error
}

func (b *identifierTestBuilder) Build(_ context.Context, _ []byte, input buildcampaign.Input) (buildcampaign.Result, error) {
	b.buildInput = input
	return buildcampaign.Result{CampaignID: "cf-0123456789abcdef"}, nil
}

func (b *identifierTestBuilder) AddTeam(_ context.Context, _ []byte, _ buildcampaign.AddTeamInput) (buildcampaign.AddTeamResult, error) {
	return buildcampaign.AddTeamResult{}, b.addErr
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

func (b *identifierTestBuilder) CreateMatch(context.Context, []byte, buildcampaign.MatchInput) (buildcampaign.MatchResult, error) {
	return buildcampaign.MatchResult{}, nil
}

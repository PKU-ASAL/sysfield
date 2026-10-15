package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

func (s *Server) handleUpdateCampaignScenarios(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Expected  []string `json:"expected_revision_ids"`
		Scenarios []struct {
			RevisionID  string `json:"revision_id"`
			DisplayName string `json:"display_name"`
		} `json:"scenarios"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil || input.Expected == nil {
		writeError(w, http.StatusBadRequest, errors.New("expected_revision_ids and scenarios are required"))
		return
	}
	scenarios := make([]buildcampaign.ScenarioInput, 0, len(input.Scenarios))
	for _, sc := range input.Scenarios {
		scenarios = append(scenarios, buildcampaign.ScenarioInput{RevisionID: sc.RevisionID, DisplayName: sc.DisplayName})
	}
	err := s.builder.UpdateScenarios(r.Context(), r.PathValue("campaign_id"), input.Expected, scenarios)
	if err != nil {
		status := http.StatusInternalServerError
		switch {
		case errors.Is(err, buildcampaign.ErrInvalidCampaign):
			status = http.StatusBadRequest
		case errors.Is(err, campaign.ErrNotFound), errors.Is(err, buildcampaign.ErrScenarioNotFound):
			status = http.StatusNotFound
		case errors.Is(err, buildcampaign.ErrScenariosFrozen):
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"updated": true})
}

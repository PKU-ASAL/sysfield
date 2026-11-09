package httpapi

import (
	"encoding/json"
	"errors"
	release "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
	"net/http"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

func (s *Server) handleUpdateCampaignScenarios(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Expected  []string `json:"expected_revision_ids"`
		Scenarios []struct {
			RevisionID  string        `json:"revision_id"`
			DisplayName string        `json:"display_name"`
			Release     *release.Rule `json:"release,omitempty"`
		} `json:"scenarios"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil || input.Expected == nil {
		writeError(w, http.StatusBadRequest, errors.New("expected_revision_ids and scenarios are required"))
		return
	}
	scenarios := make([]buildcampaign.ScenarioInput, 0, len(input.Scenarios))
	for _, sc := range input.Scenarios {
		scenarios = append(scenarios, buildcampaign.ScenarioInput{RevisionID: sc.RevisionID, DisplayName: sc.DisplayName, Release: sc.Release})
	}
	err := s.builder.UpdateScenarios(r.Context(), r.PathValue("campaign_id"), input.Expected, scenarios)
	if err != nil {
		if releaseError(w, err) {
			return
		}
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

func (s *Server) handleImportCampaignScenarios(w http.ResponseWriter, r *http.Request) {
	s.handleScenarioChange(w, r, true)
}
func (s *Server) handleRetireCampaignScenario(w http.ResponseWriter, r *http.Request) {
	s.handleScenarioChange(w, r, false)
}
func (s *Server) handleScenarioChange(w http.ResponseWriter, r *http.Request, importing bool) {
	mutator, ok := s.builder.(buildcampaign.ScenarioMutator)
	if !ok {
		writeError(w, 503, errors.New("scenario changes unavailable"))
		return
	}
	var in buildcampaign.ScenarioChange
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		writeError(w, 400, err)
		return
	}
	in.CampaignID = r.PathValue("campaign_id")
	var result buildcampaign.ScenarioChangeResult
	var err error
	if importing {
		result, err = mutator.ImportScenarios(r.Context(), s.masterKey, in)
	} else {
		result, err = mutator.RetireScenario(r.Context(), in)
	}
	if err != nil {
		if releaseError(w, err) {
			return
		}
		var conflict *buildcampaign.ScenarioConflict
		switch {
		case errors.As(err, &conflict):
			writeJSON(w, 409, map[string]any{"error": conflict.Message, "blockers": conflict.Blockers})
		case errors.Is(err, buildcampaign.ErrScenariosFrozen):
			writeError(w, 409, err)
		case errors.Is(err, buildcampaign.ErrInvalidCampaign):
			writeError(w, 400, err)
		case errors.Is(err, campaign.ErrNotFound), errors.Is(err, buildcampaign.ErrScenarioNotFound):
			writeError(w, 404, err)
		default:
			writeError(w, 500, err)
		}
		return
	}
	writeJSON(w, 200, result)
}

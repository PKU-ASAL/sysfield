package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
)

// handleBuildCampaign commits a campaign roster: it decodes the roster JSON
// and hands it to the build use case, which owns validation, matrix expansion,
// canary derivation, and the single-transaction persistence. The handler maps
// the use case's invalid-input sentinel to 400 and everything else to 500.
func (s *Server) handleBuildCampaign(w http.ResponseWriter, r *http.Request) {
	var req buildCampaignRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	input := buildcampaign.Input{
		CampaignID:      req.CampaignID,
		Name:            req.Name,
		Disclosure:      req.Disclosure,
		WindowOpenAt:    req.WindowOpenAt,
		WindowCloseAt:   req.WindowCloseAt,
		ReadyDeadlineAt: req.ReadyDeadlineAt,
	}
	for _, team := range req.Teams {
		input.Teams = append(input.Teams, buildcampaign.TeamInput{ID: team.ID, Name: team.Name})
	}
	for _, sc := range req.Scenarios {
		input.Scenarios = append(input.Scenarios, buildcampaign.ScenarioInput{RevisionID: sc.RevisionID, DisplayName: sc.DisplayName})
	}

	result, err := s.builder.Build(r.Context(), s.masterKey, input)
	if err != nil {
		switch {
		case errors.Is(err, buildcampaign.ErrInvalidCampaign):
			writeError(w, http.StatusBadRequest, err)
		case errors.Is(err, buildcampaign.ErrScenarioNotFound):
			writeError(w, http.StatusNotFound, err)
		default:
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}

	writeJSON(w, http.StatusCreated, buildCampaignResult{
		CampaignID:      result.CampaignID,
		AssignmentCount: result.AssignmentCount,
	})
}

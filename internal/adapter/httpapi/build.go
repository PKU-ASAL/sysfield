package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
)

// handleBuildCampaign commits a campaign frame: it decodes the frame JSON and
// hands it to the build use case, which validates and resolves scenarios. Teams
// are not part of build — they are added afterwards via handleAddTeam.
func (s *Server) handleBuildCampaign(w http.ResponseWriter, r *http.Request) {
	var req buildCampaignRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	input := buildcampaign.Input{
		CampaignID:    req.CampaignID,
		Name:          req.Name,
		Disclosure:    req.Disclosure,
		MaxTeams:      req.MaxTeams,
		WindowOpenAt:  req.WindowOpenAt,
		WindowCloseAt: req.WindowCloseAt,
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

	response := buildCampaignResult{CampaignID: result.CampaignID}
	if err := s.ensureCampaignScoring(r.Context(), result.CampaignID); err != nil {
		response.ScoringSyncError = "比赛已创建，但计分赛题同步失败；开赛时会自动重试。"
	}
	writeJSON(w, http.StatusCreated, response)
}

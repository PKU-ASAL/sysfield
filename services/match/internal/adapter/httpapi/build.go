package httpapi

import (
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"net/http"
	"strings"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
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
	if isE2EOperator(authentication.Principal(r.Context())) && !strings.HasPrefix(req.CampaignID, "e2e-") {
		writeSecurityError(w, identity.ErrForbidden)
		return
	}

	input := buildcampaign.Input{
		CampaignID: req.CampaignID,
		Name:       req.Name,
		Disclosure: req.Disclosure,
		Mode:       campaign.Mode(req.Mode),
		MaxTeams:   req.MaxTeams,
		ResetMax:   req.ResetMax, ResetCooldownSeconds: req.ResetCooldownSeconds,
		WindowOpenAt:  req.WindowOpenAt,
		WindowCloseAt: req.WindowCloseAt,
	}
	for _, sc := range req.Scenarios {
		input.Scenarios = append(input.Scenarios, buildcampaign.ScenarioInput{RevisionID: sc.RevisionID, DisplayName: sc.DisplayName, Release: sc.Release})
	}

	result, err := s.builder.Build(r.Context(), s.masterKey, input)
	if err != nil {
		if releaseError(w, err) {
			return
		}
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
	writeJSON(w, http.StatusCreated, response)
}

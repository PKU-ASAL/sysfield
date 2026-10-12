package httpapi

import (
	"errors"
	"net/http"
)

type matchGroupEnvironmentResult struct {
	AssignmentID       string `json:"assignment_id"`
	ScenarioRevisionID string `json:"scenario_revision_id"`
	Ordinal            int    `json:"ordinal"`
}

type matchGroupResult struct {
	ID                    string                        `json:"id"`
	CampaignID            string                        `json:"campaign_id"`
	RedTeamID             string                        `json:"red_team_id"`
	BlueTeamID            string                        `json:"blue_team_id,omitempty"`
	Finalized             bool                          `json:"finalized"`
	MaxActiveEnvironments int                           `json:"max_active_environments"`
	Environments          []matchGroupEnvironmentResult `json:"environments"`
}

func (s *Server) handleListMatchGroups(w http.ResponseWriter, r *http.Request) {
	if s.matchGroups == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("match group reader unavailable"))
		return
	}
	groups, err := s.matchGroups.ListGroups(r.Context(), r.PathValue("campaign_id"))
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("match group inventory unavailable"))
		return
	}
	out := make([]matchGroupResult, 0, len(groups))
	for _, group := range groups {
		item := matchGroupResult{
			ID: group.ID, CampaignID: group.CampaignID, RedTeamID: group.RedTeamID,
			BlueTeamID: group.BlueTeamID, Finalized: group.Finalized,
			MaxActiveEnvironments: group.MaxActiveEnvironments,
			Environments:          make([]matchGroupEnvironmentResult, 0, len(group.Environments)),
		}
		for _, environment := range group.Environments {
			item.Environments = append(item.Environments, matchGroupEnvironmentResult{
				AssignmentID:       environment.AssignmentID,
				ScenarioRevisionID: environment.ScenarioRevisionID,
				Ordinal:            environment.Ordinal,
			})
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"match_groups": out})
}

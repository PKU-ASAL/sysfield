package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/app/matchgroups"
	"github.com/pku-asal/cyberfield/internal/app/query"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/identity"
)

type pairingBuilder interface {
	CreatePairing(context.Context, []byte, buildcampaign.PairingInput) (buildcampaign.PairingResult, error)
}

func (s *Server) handleCreatePairing(w http.ResponseWriter, r *http.Request) {
	builder, ok := s.builder.(pairingBuilder)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, errors.New("Match pairing creation unavailable"))
		return
	}
	var in struct {
		RedTeamID  string   `json:"red_team_id"`
		BlueTeamID string   `json:"blue_team_id"`
		Revisions  []string `json:"revision_ids"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in) != nil || in.RedTeamID == "" || in.BlueTeamID == "" {
		writeError(w, http.StatusBadRequest, errors.New("red_team_id and blue_team_id are required"))
		return
	}
	result, err := builder.CreatePairing(r.Context(), s.masterKey, buildcampaign.PairingInput{
		CampaignID: r.PathValue("campaign_id"), RedTeamID: in.RedTeamID,
		BlueTeamID: in.BlueTeamID, RevisionIDs: in.Revisions,
	})
	if err != nil {
		if errors.Is(err, buildcampaign.ErrInvalidCampaign) {
			writeError(w, http.StatusBadRequest, err)
		} else {
			writeError(w, http.StatusConflict, err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"match_group_id": result.MatchGroupID, "assignment_ids": result.AssignmentIDs})
}

func (s *Server) handleInitializeMatch(w http.ResponseWriter, r *http.Request) {
	if s.matchGroups == nil || s.builder == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("Match initialization unavailable"))
		return
	}
	campaignID := r.PathValue("campaign_id")
	groups, err := s.matchGroups.ListGroups(r.Context(), campaignID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("Match inventory unavailable"))
		return
	}
	for _, group := range groups {
		if group.ID != r.PathValue("match_group_id") {
			continue
		}
		if len(group.Environments) != 0 {
			writeError(w, http.StatusConflict, errors.New("Match already has environments"))
			return
		}
		result, err := s.builder.AddTeam(r.Context(), s.masterKey, buildcampaign.AddTeamInput{CampaignID: campaignID, TeamID: group.RedTeamID})
		if err != nil {
			writeError(w, http.StatusConflict, err)
			return
		}
		if result.AssignmentCount == 0 {
			writeError(w, http.StatusConflict, errors.New("Match is not an offensive red team"))
			return
		}
		writeJSON(w, http.StatusOK, map[string]int{"assignment_count": result.AssignmentCount})
		return
	}
	writeError(w, http.StatusNotFound, query.ErrNotFound)
}

func (s *Server) matchObserverForAssignment(ctx context.Context, assignment campaign.Assignment) (string, error) {
	if s.matchGroups == nil {
		return "", identity.ErrForbidden
	}
	groups, err := s.matchGroups.ListGroups(ctx, assignment.CampaignID)
	if err != nil {
		return "", err
	}
	for _, group := range groups {
		if group.RedTeamID != assignment.RedTeamID {
			continue
		}
		for _, environment := range group.Environments {
			if environment.AssignmentID == assignment.ID {
				return group.BlueTeamID, nil
			}
		}
	}
	return "", identity.ErrForbidden
}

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
			BlueTeamID:            group.BlueTeamID,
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

func (s *Server) handleSetMatchObserver(w http.ResponseWriter, r *http.Request) {
	var in struct {
		BlueTeamID string `json:"blue_team_id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil || in.BlueTeamID == "" {
		writeError(w, http.StatusBadRequest, errors.New("blue_team_id is required"))
		return
	}
	s.setMatchObserver(w, r, in.BlueTeamID)
}

func (s *Server) handleRevokeMatchObserver(w http.ResponseWriter, r *http.Request) {
	s.setMatchObserver(w, r, "")
}

func (s *Server) setMatchObserver(w http.ResponseWriter, r *http.Request, blueTeamID string) {
	writer, ok := s.matchGroups.(matchgroups.ObserverWriter)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, errors.New("Match observer management unavailable"))
		return
	}
	if err := writer.SetObserver(r.Context(), r.PathValue("campaign_id"), r.PathValue("match_group_id"), blueTeamID); err != nil {
		if errors.Is(err, query.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
		} else {
			writeError(w, http.StatusConflict, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

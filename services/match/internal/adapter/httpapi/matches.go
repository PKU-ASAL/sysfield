package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/matches"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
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
		if releaseError(w, err) {
			return
		}
		if errors.Is(err, buildcampaign.ErrInvalidCampaign) {
			writeError(w, http.StatusBadRequest, err)
		} else {
			writeError(w, http.StatusConflict, err)
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"match_id": result.MatchID, "assignment_ids": result.AssignmentIDs})
}

func (s *Server) matchObserverForAssignment(ctx context.Context, assignment campaign.Assignment) (string, error) {
	if assignment.Retired {
		return "", nil
	}
	if s.matches == nil {
		return "", identity.ErrForbidden
	}
	groups, err := s.matches.ListMatches(ctx, assignment.CampaignID)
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

type matchEnvironmentResult struct {
	Retired            bool   `json:"retired"`
	AssignmentID       string `json:"assignment_id"`
	ScenarioRevisionID string `json:"scenario_revision_id"`
	Ordinal            int    `json:"ordinal"`
}

type matchResult struct {
	ID                    string                   `json:"id"`
	CampaignID            string                   `json:"campaign_id"`
	RedTeamID             string                   `json:"red_team_id"`
	BlueTeamID            string                   `json:"blue_team_id,omitempty"`
	MaxActiveEnvironments int                      `json:"max_active_environments"`
	Environments          []matchEnvironmentResult `json:"environments"`
}

func (s *Server) handleListMatches(w http.ResponseWriter, r *http.Request) {
	if s.matches == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("Match reader unavailable"))
		return
	}
	groups, err := s.matches.ListMatches(r.Context(), r.PathValue("campaign_id"))
	if err != nil {
		if releaseError(w, err) {
			return
		}
		writeError(w, http.StatusServiceUnavailable, errors.New("Match inventory unavailable"))
		return
	}
	out := make([]matchResult, 0, len(groups))
	for _, group := range groups {
		item := matchResult{
			ID: group.ID, CampaignID: group.CampaignID, RedTeamID: group.RedTeamID,
			BlueTeamID:            group.BlueTeamID,
			MaxActiveEnvironments: group.MaxActiveEnvironments,
			Environments:          make([]matchEnvironmentResult, 0, len(group.Environments)),
		}
		for _, environment := range group.Environments {
			item.Environments = append(item.Environments, matchEnvironmentResult{
				Retired: environment.Retired, AssignmentID: environment.AssignmentID,
				ScenarioRevisionID: environment.ScenarioRevisionID,
				Ordinal:            environment.Ordinal,
			})
		}
		out = append(out, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"matches": out})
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
	writer, ok := s.matches.(matches.ObserverWriter)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, errors.New("Match observer management unavailable"))
		return
	}
	if err := writer.SetObserver(r.Context(), r.PathValue("campaign_id"), r.PathValue("match_id"), blueTeamID); err != nil {
		if errors.Is(err, query.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
		} else {
			writeError(w, http.StatusConflict, err)
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

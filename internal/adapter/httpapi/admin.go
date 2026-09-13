package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/core/access"
)

// addTeamReadyTTL is the grace period a newly added team gets to converge its
// environments, capped at the campaign's window close inside AddTeam.
const addTeamReadyTTL = 30 * time.Minute

// handleAddTeam adds a team to a campaign (auto-id when the caller leaves it
// empty), derives the team's assignments, and returns its login token.
func (s *Server) handleAddTeam(w http.ResponseWriter, r *http.Request) {
	campaignID := r.PathValue("campaign_id")
	var req addTeamRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	result, err := s.builder.AddTeam(r.Context(), s.masterKey, buildcampaign.AddTeamInput{
		CampaignID:      campaignID,
		TeamID:          req.TeamID,
		Name:            req.Name,
		ReadyDeadlineAt: time.Now().Add(addTeamReadyTTL),
	})
	if err != nil {
		switch {
		case errors.Is(err, buildcampaign.ErrTeamLimit):
			writeError(w, http.StatusConflict, err)
		case errors.Is(err, postgres.ErrNotFound):
			writeError(w, http.StatusNotFound, err)
		default:
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}

	// 同步 CTFd 计分层：为动态队伍创建 captain 用户 + team + membership，否则该队
	// 下载接入包时 CTFd access 插件校验 captain 凭据会失败（invalid credentials）。
	// CTFd 未配置时跳过（与 package/contestant 端点一致）。
	if s.ctfd != nil {
		if err := s.ctfd.EnsureCaptain(r.Context(), campaignID, result.TeamID, req.Name); err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Errorf("ctfd: ensure captain: %w", err))
			return
		}
	}

	writeJSON(w, http.StatusOK, addTeamResult{
		CampaignID: campaignID,
		TeamID:     result.TeamID,
		Name:       req.Name,
		Token:      access.SignContestantToken(s.masterKey, campaignID, result.TeamID),
	})
}

// handleListTeams returns a campaign's teams.
func (s *Server) handleListTeams(w http.ResponseWriter, r *http.Request) {
	campaignID := r.PathValue("campaign_id")

	detail, err := s.store.GetCampaignDetail(r.Context(), campaignID)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	teams := make([]teamEntry, 0, len(detail.Teams))
	for _, t := range detail.Teams {
		teams = append(teams, teamEntry{CampaignID: campaignID, TeamID: t.ID, Name: t.Name})
	}
	writeJSON(w, http.StatusOK, teamListResult{Teams: teams})
}

// handleMintToken (re)derives a team's login token. It is stateless and
// idempotent: the same (campaign, team) always yields the same token.
func (s *Server) handleMintToken(w http.ResponseWriter, r *http.Request) {
	var req tokenRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.CampaignID == "" || req.TeamID == "" {
		writeError(w, http.StatusBadRequest, errors.New("httpapi: mint token requires campaign_id and team_id"))
		return
	}
	writeJSON(w, http.StatusOK, tokenResult{Token: access.SignContestantToken(s.masterKey, req.CampaignID, req.TeamID)})
}

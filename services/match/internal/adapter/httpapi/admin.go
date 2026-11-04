package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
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
		case errors.Is(err, buildcampaign.ErrTeamLimit), errors.Is(err, buildcampaign.ErrScenariosFrozen):
			writeError(w, http.StatusConflict, err)
		case errors.Is(err, buildcampaign.ErrInvalidCampaign):
			writeError(w, http.StatusBadRequest, err)
		case errors.Is(err, query.ErrNotFound):
			writeError(w, http.StatusNotFound, err)
		default:
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}

	teamToken, expiresAt, tokenErr := s.issueTeamToken(r.Context(), campaignID, result.TeamID)
	if tokenErr != nil {
		writeError(w, http.StatusInternalServerError, tokenErr)
		return
	}
	writeJSON(w, http.StatusOK, addTeamResult{
		CampaignID: campaignID,
		TeamID:     result.TeamID,
		Name:       req.Name,
		TeamToken:  teamToken,
		ExpiresAt:  expiresAt,
	})
}

func (s *Server) issueTeamToken(ctx context.Context, campaignID, teamID string) (string, time.Time, error) {
	detail, err := s.campaigns.GetCampaignDetail(ctx, campaignID)
	if err != nil {
		return "", time.Time{}, err
	}
	plain := "cf_team_" + randomOpaque()
	expires := detail.Campaign.WindowCloseAt
	if _, err := s.enrollment.IssueTeamToken(ctx, campaignID, teamID, opaqueHash(plain), expires); err != nil {
		return "", time.Time{}, err
	}
	return plain, expires, nil
}

func (s *Server) issueTeamTokenIfMissing(ctx context.Context, campaignID, teamID string) (string, error) {
	detail, err := s.campaigns.GetCampaignDetail(ctx, campaignID)
	if err != nil {
		return "", err
	}
	plain := "cf_team_" + randomOpaque()
	_, created, err := s.enrollment.IssueTeamTokenIfMissing(ctx, campaignID, teamID, opaqueHash(plain), detail.Campaign.WindowCloseAt)
	if err != nil || !created {
		return "", err
	}
	return plain, nil
}

// handleListTeams returns a campaign's teams.
func (s *Server) handleListTeams(w http.ResponseWriter, r *http.Request) {
	campaignID := r.PathValue("campaign_id")

	detail, err := s.campaigns.GetCampaignDetail(r.Context(), campaignID)
	if errors.Is(err, query.ErrNotFound) {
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

func (s *Server) handleIssueTeamToken(w http.ResponseWriter, r *http.Request) {
	if s.enrollment == nil {
		writeError(w, 503, userError("队伍加入凭据服务尚未配置"))
		return
	}
	campaignID, teamID := r.PathValue("campaign_id"), r.PathValue("team_id")
	detail, err := s.campaigns.GetCampaignDetail(r.Context(), campaignID)
	if err != nil {
		writeError(w, 404, err)
		return
	}
	found := false
	for _, t := range detail.Teams {
		if t.ID == teamID {
			found = true
			break
		}
	}
	if !found {
		writeError(w, 404, userError("队伍不存在"))
		return
	}
	plain := "cf_team_" + randomOpaque()
	expires := detail.Campaign.WindowCloseAt
	if string(detail.Campaign.State) == "archived" || !expires.After(time.Now()) {
		writeError(w, 409, userError("比赛已结束，无法签发加入凭据"))
		return
	}
	if _, err := s.enrollment.IssueTeamToken(r.Context(), campaignID, teamID, opaqueHash(plain), expires); err != nil {
		writeError(w, 500, userError("生成队伍加入凭据失败"))
		return
	}
	writeJSON(w, 201, map[string]any{"campaign_id": campaignID, "team_id": teamID, "token": plain, "expires_at": expires})
}

func (s *Server) handleRevokeTeamToken(w http.ResponseWriter, r *http.Request) {
	if s.enrollment == nil {
		writeError(w, 503, userError("队伍加入凭据服务尚未配置"))
		return
	}
	err := s.enrollment.RevokeTeamToken(r.Context(), r.PathValue("campaign_id"), r.PathValue("team_id"))
	if err != nil {
		writeError(w, 500, userError("撤销队伍加入凭据失败"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRevokeTeamSessions(w http.ResponseWriter, r *http.Request) {
	if err := s.enrollment.RevokeTeamSessions(r.Context(), r.PathValue("campaign_id"), r.PathValue("team_id")); err != nil {
		writeError(w, http.StatusInternalServerError, userError("撤销队伍登录 session 失败"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

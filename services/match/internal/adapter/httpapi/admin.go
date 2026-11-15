package httpapi

import (
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
	"io"
	"net/http"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
)

// addTeamReadyTTL is the grace period a newly added team gets to converge its
// environments, capped at the campaign's window close inside AddTeam.
const addTeamReadyTTL = 30 * time.Minute

// handleAddTeam adds a team to a campaign (auto-id when the caller leaves it
// empty), derives the team's assignments, and returns its login token.
func (s *Server) handleAddTeam(w http.ResponseWriter, r *http.Request) {
	if s.invitations == nil {
		writeError(w, 503, errors.New("invitation service unavailable"))
		return
	}
	var req struct {
		Name           string `json:"name"`
		Email          string `json:"email"`
		IdempotencyKey string `json:"idempotency_key"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, 400, err)
		return
	}
	result, err := s.invitations.Create(r.Context(), r.PathValue("campaign_id"), req.Name, req.Email, req.IdempotencyKey)
	if err != nil {
		writeError(w, 409, userError("队伍邀请操作失败，请检查资料、比赛状态或刷新后重试"))
		return
	}
	writeJSON(w, 200, result)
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
	if s.invitations == nil {
		writeError(w, 503, errors.New("invitation service unavailable"))
		return
	}
	p := authentication.Principal(r.Context())
	result, raw, err := s.invitations.Reset(r.Context(), r.PathValue("campaign_id"), r.PathValue("team_id"), p.SubjectID)
	if err != nil {
		writeError(w, 409, userError("队伍邀请操作失败，请检查资料、比赛状态或刷新后重试"))
		return
	}
	writeJSON(w, 201, map[string]any{"team_id": result.TeamID, "invitation": raw, "expires_at": result.ExpiresAt})
}

func (s *Server) handleRevokeTeamSessions(w http.ResponseWriter, r *http.Request) {
	if err := s.enrollment.RevokeTeamSessions(r.Context(), r.PathValue("campaign_id"), r.PathValue("team_id")); err != nil {
		writeError(w, http.StatusInternalServerError, userError("撤销队伍登录 session 失败"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleBatchInvitations(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.invitations == nil {
		writeError(w, 503, errors.New("invitation service unavailable"))
		return
	}
	store, ok := s.invitations.Store.(enrollment.BatchInvitationStore)
	if !ok {
		writeError(w, 503, errors.New("batch invitation service unavailable"))
		return
	}
	var req struct {
		TeamIDs []string `json:"team_ids"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		writeError(w, 400, enrollment.ErrBatchInvitations)
		return
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		writeError(w, 400, enrollment.ErrBatchInvitations)
		return
	}
	result, err := enrollment.IssueBatch(r.Context(), store, r.PathValue("campaign_id"), authentication.Principal(r.Context()).SubjectID, req.TeamIDs)
	if err != nil {
		writeError(w, 409, userError("批量签发未完成或结果未知，请刷新名单核对；再次签发会使上一批未使用邀请失效"))
		return
	}
	writeJSON(w, 200, result)
}

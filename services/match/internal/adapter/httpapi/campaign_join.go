package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/buildcampaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

func (s *Server) joinBrowserCampaign(r *http.Request, session browserauth.Session, campaignID, codeHash string) (buildcampaign.AddTeamResult, error) {
	if s.builder == nil || s.sessionStore() == nil || session.User.Status != "approved" {
		return buildcampaign.AddTeamResult{}, errors.New("approved browser account required")
	}
	result, err := s.builder.AddTeam(r.Context(), s.masterKey, buildcampaign.AddTeamInput{
		AccessCodeHash: codeHash, CampaignID: campaignID, MemberUserID: session.User.ID, Name: session.User.Name,
		ReadyDeadlineAt: time.Now().Add(addTeamReadyTTL),
	})
	if err != nil {
		return buildcampaign.AddTeamResult{}, err
	}
	if err := s.sessionStore().SelectMembership(r.Context(), session.TokenHash, campaignID, result.TeamID); err != nil {
		return buildcampaign.AddTeamResult{}, err
	}
	if err := s.activateBrowserCampaign(r, session, campaignID, result.TeamID); err != nil {
		return buildcampaign.AddTeamResult{}, err
	}
	return result, nil
}

func (s *Server) activateBrowserCampaign(r *http.Request, session browserauth.Session, campaignID, teamID string) error {
	if s.campaigns != nil {
		detail, err := s.campaigns.GetCampaignDetail(r.Context(), campaignID)
		if err != nil {
			return err
		}
		if detail.Campaign.State == campaign.StateOpen && detail.Campaign.Mode != campaign.ModeAdversarial {
			p := identity.Principal{Kind: identity.User, SubjectID: session.User.ID, Role: session.User.Role, CampaignID: campaignID, TeamID: teamID}
			if err := s.activateInitialEnvironments(r.Context(), campaignID, teamID, p); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) handleCampaignJoin(w http.ResponseWriter, r *http.Request) {
	session, ok := s.requireBrowserWrite(w, r)
	if !ok {
		return
	}
	if !s.allowBrowserJoin(w, r, session) {
		return
	}
	var req struct {
		AccessCode string `json:"access_code"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	if err := decoder.Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, 400, errors.New("比赛码参数无效"))
		return
	}
	result, err := s.joinBrowserCampaign(r, session, r.PathValue("campaign_id"), accessCodeHash(strings.ToLower(strings.TrimSpace(req.AccessCode))))
	if err != nil {
		writeError(w, http.StatusConflict, errors.New("campaign enrollment unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"campaign_id": r.PathValue("campaign_id"), "joined": true, "assignment_count": result.AssignmentCount})
}

func (s *Server) allowBrowserJoin(w http.ResponseWriter, r *http.Request, session browserauth.Session) bool {
	if session.User.Status != "approved" {
		writeError(w, 403, errors.New("账户尚未批准或已暂停"))
		return false
	}
	limiter, ok := s.sessionStore().(interface {
		AllowJoinAttempt(context.Context, string) (bool, error)
	})
	if !ok {
		writeError(w, 503, errors.New("报名服务暂不可用"))
		return false
	}
	allowed, err := limiter.AllowJoinAttempt(r.Context(), session.TokenHash)
	if err != nil {
		writeError(w, 503, errors.New("报名服务暂不可用"))
		return false
	}
	if !allowed {
		writeError(w, 429, errors.New("尝试过于频繁，请一分钟后重试"))
		return false
	}
	return true
}

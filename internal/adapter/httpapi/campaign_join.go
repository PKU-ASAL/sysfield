package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/pku-asal/cyberfield/internal/app/browserauth"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"github.com/pku-asal/cyberfield/internal/core/identity"
)

func (s *Server) joinBrowserCampaign(r *http.Request, session browserauth.Session, campaignID string) (buildcampaign.AddTeamResult, error) {
	if s.builder == nil || s.sessionStore() == nil || session.User.Status != "approved" {
		return buildcampaign.AddTeamResult{}, errors.New("approved browser account required")
	}
	result, err := s.builder.AddTeam(r.Context(), s.masterKey, buildcampaign.AddTeamInput{
		CampaignID: campaignID, MemberUserID: session.User.ID, Name: session.User.Name,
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
		if detail.Campaign.State == campaign.StateOpen {
			p := identity.Principal{Kind: identity.User, SubjectID: session.User.ID, Role: session.User.Role, CampaignID: campaignID, TeamID: teamID}
			if err := s.activateInitialEnvironments(r.Context(), campaignID, teamID, p); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Server) handleCampaignJoin(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil {
		writeError(w, http.StatusConflict, errors.New("user enrollment requires OIDC"))
		return
	}
	session, ok := s.requireBrowserWrite(w, r)
	if !ok {
		return
	}
	result, err := s.joinBrowserCampaign(r, session, r.PathValue("campaign_id"))
	if err != nil {
		writeError(w, http.StatusConflict, errors.New("campaign enrollment unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"campaign_id": r.PathValue("campaign_id"), "joined": true, "assignment_count": result.AssignmentCount})
}

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

type userApprovalStore interface {
	ListUsers(context.Context) ([]browserauth.User, error)
	ListAvailableCampaigns(context.Context, string) ([]browserauth.CampaignParticipation, error)
	SetUserStatus(context.Context, string, string, string) error
}

func (s *Server) handleContestantCampaigns(w http.ResponseWriter, r *http.Request) {
	if s.users == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("campaign list unavailable"))
		return
	}
	session, err := s.browserSession(r)
	if err != nil {
		writeError(w, http.StatusUnauthorized, errors.New("browser session required"))
		return
	}
	items, err := s.users.ListAvailableCampaigns(r.Context(), session.User.ID)
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("campaign list unavailable"))
		return
	}
	if session.ScopeCampaignID != "" {
		selected := []browserauth.CampaignParticipation{}
		for _, item := range items {
			if item.ID == session.ScopeCampaignID && item.Joined {
				selected = append(selected, item)
			}
		}
		items = selected
	}
	writeJSON(w, http.StatusOK, map[string]any{"campaigns": items})
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	if s.users == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("user approval unavailable"))
		return
	}
	users, err := s.users.ListUsers(r.Context())
	if err != nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("user list unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": users})
}

func (s *Server) handleSetUserStatus(w http.ResponseWriter, r *http.Request) {
	if s.users == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("user approval unavailable"))
		return
	}
	actor, ok := s.requireBrowserWrite(w, r)
	if !ok {
		return
	}
	if actor.User.Role != "admin" && actor.User.Role != "super_admin" {
		writeSecurityError(w, identity.ErrForbidden)
		return
	}
	var input struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&input); err != nil || input.Status != "approved" && input.Status != "suspended" {
		writeError(w, http.StatusBadRequest, errors.New("status must be approved or suspended"))
		return
	}
	if err := s.users.SetUserStatus(r.Context(), r.PathValue("user_id"), input.Status, actor.User.ID); err != nil {
		writeError(w, http.StatusConflict, errors.New("user status cannot be changed"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

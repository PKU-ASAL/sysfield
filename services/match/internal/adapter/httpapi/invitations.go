package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/enrollment"
)

func (s *Server) invitationRequest(w http.ResponseWriter, r *http.Request) (string, bool) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if s.invitations == nil {
		writeError(w, 503, errors.New("invitation service unavailable"))
		return "", false
	}
	if r.Header.Get("Origin") != s.authOrigin() {
		writeError(w, 403, errors.New("invalid origin"))
		return "", false
	}
	if s.budget != nil && !s.budget.allow("invite:"+requestPeer(r), 20, time.Now()) {
		w.Header().Set("Retry-After", "60")
		writeError(w, 429, errors.New("too many attempts"))
		return "", false
	}
	var input struct {
		Invitation string `json:"invitation"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&input); err != nil || len(input.Invitation) != 50 {
		writeError(w, 400, enrollment.ErrInvitation)
		return "", false
	}
	return input.Invitation, true
}
func (s *Server) handleTeamInvitation(w http.ResponseWriter, r *http.Request) {
	raw, ok := s.invitationRequest(w, r)
	if !ok {
		return
	}
	result, err := s.invitations.Store.Invitation(r.Context(), enrollment.Digest(raw))
	if err != nil {
		writeError(w, 409, enrollment.ErrInvitation)
		return
	}
	writeJSON(w, 200, result)
}
func (s *Server) handleTeamActivate(w http.ResponseWriter, r *http.Request) {
	raw, ok := s.invitationRequest(w, r)
	if !ok {
		return
	}
	result, err := s.invitations.Activate(r.Context(), raw)
	if err != nil {
		writeError(w, 409, enrollment.ErrInvitation)
		return
	}
	s.setAuthCookie(w, sessionCookie, result.BrowserSession, max(0, int(time.Until(result.SessionExpiresAt).Seconds())))
	writeJSON(w, 201, map[string]any{"campaign_id": result.CampaignID, "team_id": result.TeamID, "name": result.Name, "token": result.TeamToken})
}

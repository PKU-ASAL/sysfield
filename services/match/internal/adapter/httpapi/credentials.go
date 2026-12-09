package httpapi

import (
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/credentials"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"net/http"
	"time"
)

func (s *Server) handleCreateCredential(w http.ResponseWriter, r *http.Request) {
	if s.credentials == nil {
		writeError(w, 503, errors.New("credential service unavailable"))
		return
	}
	p := authentication.Principal(r.Context())
	if p.TokenID != "" {
		writeSecurityError(w, identity.ErrForbidden)
		return
	}
	var in struct {
		Name         string    `json:"name"`
		CampaignID   string    `json:"campaign_id"`
		TeamID       string    `json:"team_id"`
		AssignmentID string    `json:"assignment_id"`
		Service      string    `json:"service"`
		Scopes       []string  `json:"scopes"`
		ExpiresAt    time.Time `json:"expires_at"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		writeError(w, 400, errors.New("invalid credential request"))
		return
	}
	target := identity.Principal{Kind: p.Kind, SubjectID: p.SubjectID, Scopes: []string{authorization.FlagSubmit}}
	if in.Service != "" {
		if in.AssignmentID != "" {
			writeError(w, 400, errors.New("service credentials cannot be assignment-bound"))
			return
		}
		target = identity.Principal{Kind: identity.Service, SubjectID: in.Service, Scopes: in.Scopes, Bounds: identity.Bounds{CampaignID: in.CampaignID, TeamID: in.TeamID}}
	} else {
		if in.CampaignID != "" || in.TeamID != "" {
			writeError(w, 400, errors.New("participant bounds are derived from assignment"))
			return
		}
		row, err := s.assignments.GetAssignment(r.Context(), in.AssignmentID)
		if err != nil {
			if releaseError(w, err) {
				return
			}
			writeError(w, 404, errors.New("assignment unavailable"))
			return
		}
		a := row.Assignment
		if a.Retired {
			writeSecurityError(w, identity.ErrForbidden)
			return
		}
		teamID := p.TeamID
		observer, err := s.matchObserverForAssignment(r.Context(), a)
		if err != nil {
			if releaseError(w, err) {
				return
			}
			if errors.Is(err, identity.ErrForbidden) {
				writeSecurityError(w, err)
			} else {
				writeError(w, 503, errors.New("Match observation authorization unavailable"))
			}
			return
		}
		if teamID != "" && teamID == observer {
			target.Scopes = []string{authorization.ObservationsRead, authorization.ObservationsExport}
		} else if teamID == "" || teamID != a.RedTeamID {
			writeSecurityError(w, identity.ErrForbidden)
			return
		}
		target.Bounds = identity.Bounds{CampaignID: a.CampaignID, TeamID: teamID, AssignmentID: a.ID, Generation: a.Generation}

		if err = authorization.Check(p, authorization.CredentialsManage, target.Bounds); err != nil {
			writeSecurityError(w, err)
			return
		}
		if len(in.Scopes) > 0 {
			target.Scopes = in.Scopes
		}
		if in.ExpiresAt.IsZero() {
			c, err := s.campaigns.GetCampaignDetail(r.Context(), a.CampaignID)
			if err != nil {
				if releaseError(w, err) {
					return
				}
				writeError(w, 503, err)
				return
			}
			in.ExpiresAt = c.Campaign.WindowCloseAt
			if max := time.Now().Add(30 * 24 * time.Hour); in.ExpiresAt.After(max) {
				in.ExpiresAt = max
			}
		}
	}
	t, raw, err := s.credentials.Issue(r.Context(), p, credentials.Token{Name: in.Name, Principal: target, ExpiresAt: in.ExpiresAt})
	if err != nil {
		if releaseError(w, err) {
			return
		}
		if errors.Is(err, credentials.ErrInvalidRequest) {
			writeError(w, 400, err)
		} else if errors.Is(err, credentials.ErrNotReady) {
			writeError(w, 409, userError("当前赛题环境尚未就绪"))
		} else {
			writeSecurityError(w, err)
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 201, map[string]any{"credential": t, "token": raw})
}
func (s *Server) handleListCredentials(w http.ResponseWriter, r *http.Request) {
	if s.credentials == nil {
		writeError(w, 503, errors.New("credential service unavailable"))
		return
	}
	ts, err := s.credentials.List(r.Context(), authentication.Principal(r.Context()), r.URL.Query().Get("assignment_id"))
	if err != nil {
		if releaseError(w, err) {
			return
		}
		writeSecurityError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"credentials": ts})
}
func (s *Server) handleRevokeCredential(w http.ResponseWriter, r *http.Request) {
	if s.credentials == nil {
		writeError(w, 503, errors.New("credential service unavailable"))
		return
	}
	if err := s.credentials.Revoke(r.Context(), authentication.Principal(r.Context()), r.PathValue("credential_id")); err != nil {
		writeSecurityError(w, err)
		return
	}
	w.WriteHeader(204)
}

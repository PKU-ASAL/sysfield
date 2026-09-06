package httpapi

import (
	"errors"
	"net/http"

	appaccess "github.com/pku-asal/cyberfield/internal/app/access"
)

// accessCredential is components/schemas/AccessCredential: the structured
// credential handed to a team, deliberately NOT a wg-quick config string — that
// serialization and the data-plane registration belong to the wireguard
// adapter (C3b), not this handler.
type accessCredential struct {
	AssignmentID string   `json:"assignment_id"`
	PeerID       string   `json:"peer_id"`
	PrivateKey   string   `json:"private_key"`
	AllowedIPs   []string `json:"allowed_ips"`
	TunnelIP     string   `json:"tunnel_ip"`
}

// handleGrantAccess grants a team access to its ready environment. It maps the
// use case's not-found sentinel to 404 and its not-ready / window-closed
// sentinels to 409, everything else to 500; a success returns 201 with the
// structured credential.
func (s *Server) handleGrantAccess(w http.ResponseWriter, r *http.Request) {
	assignmentID := r.PathValue("assignment_id")

	profile, err := s.access.GrantAccess(r.Context(), assignmentID)
	if err != nil {
		switch {
		case errors.Is(err, appaccess.ErrNotFound):
			writeError(w, http.StatusNotFound, err)
		case errors.Is(err, appaccess.ErrNotReady), errors.Is(err, appaccess.ErrWindowClosed):
			writeError(w, http.StatusConflict, err)
		default:
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}

	writeJSON(w, http.StatusCreated, accessCredential{
		AssignmentID: assignmentID,
		PeerID:       profile.PeerPublicKey,
		PrivateKey:   profile.PeerPrivateKey,
		AllowedIPs:   profile.AllowedIPs,
		TunnelIP:     profile.TunnelIP,
	})
}

// handleRevokeAccess marks the team's lease revoked. The use case is idempotent
// — revoking an already-revoked or absent lease is not an error — so the only
// failure path is a real store error, which is a 500. Success is 204.
func (s *Server) handleRevokeAccess(w http.ResponseWriter, r *http.Request) {
	assignmentID := r.PathValue("assignment_id")

	if err := s.access.RevokeAccess(r.Context(), assignmentID); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

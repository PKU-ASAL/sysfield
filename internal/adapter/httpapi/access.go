package httpapi

import (
	"errors"
	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"net/http"

	appaccess "github.com/pku-asal/cyberfield/internal/app/access"
)

// accessCredential is components/schemas/AccessCredential: the full credential
// handed to a team — the structured peer identity plus the data plane's
// identity and the complete wg-quick config assembled from both.
type accessCredential struct {
	AssignmentID    string   `json:"assignment_id"`
	PeerID          string   `json:"peer_id"`
	PrivateKey      string   `json:"private_key"`
	AllowedIPs      []string `json:"allowed_ips"`
	TunnelIP        string   `json:"tunnel_ip"`
	ServerPublicKey string   `json:"server_public_key"`
	Endpoint        string   `json:"endpoint"`
	WireGuardConfig string   `json:"wireguard_config"`
	Task            string   `json:"task"`
	// ContestantToken is the bearer credential the team (or its agent) presents
	// to the agent capability gateway (docs/design/agent-access-gateway.md).
}

// handleGrantAccess grants a team access to its ready environment. It maps the
// use case's not-found sentinel to 404 and its not-ready / window-closed
// sentinels to 409, everything else to 500; a success returns 201 with the
// full credential.
func (s *Server) handleGrantAccess(w http.ResponseWriter, r *http.Request) {
	if s.gate != nil {
		s.gate.Lock()
		defer s.gate.Unlock()
	}
	assignmentID := r.PathValue("assignment_id")

	grant, err := s.access.GrantAccess(r.Context(), authentication.Principal(r.Context()), assignmentID)
	if err != nil {
		switch {
		case errors.Is(err, appaccess.ErrNotFound):
			writeError(w, http.StatusNotFound, err)
		case errors.Is(err, appaccess.ErrNotReady), errors.Is(err, appaccess.ErrWindowClosed), errors.Is(err, appaccess.ErrAddressExhausted):
			writeError(w, http.StatusConflict, err)
		default:
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}

	writeJSON(w, http.StatusCreated, accessCredential{
		AssignmentID:    assignmentID,
		PeerID:          grant.Profile.PeerPublicKey,
		PrivateKey:      grant.Profile.PeerPrivateKey,
		AllowedIPs:      grant.Profile.AllowedIPs,
		TunnelIP:        grant.Profile.TunnelIP,
		ServerPublicKey: grant.ServerPublicKey,
		Endpoint:        grant.Endpoint,
		WireGuardConfig: grant.WireGuardConfig,
		Task:            grant.Task,
	})
}

// handleRevokeAccess marks the team's lease revoked and its peer deregistered.
// The use case is idempotent — revoking an already-revoked or absent lease is
// not an error — so the only failure path is a real store or data-plane error,
// which is a 500. Success is 204.
func (s *Server) handleRevokeAccess(w http.ResponseWriter, r *http.Request) {
	if s.gate != nil {
		s.gate.Lock()
		defer s.gate.Unlock()
	}
	assignmentID := r.PathValue("assignment_id")

	if err := s.access.RevokeAccess(r.Context(), assignmentID); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

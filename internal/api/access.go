package api

import (
	"errors"
	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/ingress"
	"net/http"
)

type accessResponse struct {
	ID        string                `json:"id"`
	SandboxID string                `json:"sandbox_id"`
	State     core.AccessLeaseState `json:"state"`
	ExpiresAt string                `json:"expires_at"`
	Profile   string                `json:"profile,omitempty"`
}

func (s *server) createAccessLease(w http.ResponseWriter, r *http.Request) {
	if s.ingress == nil {
		writeError(w, errors.New("ingress unavailable"))
		return
	}
	lease, _, profile, err := s.ingress.Create(r.Context(), r.PathValue("sandbox"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, accessResponse{ID: lease.ID(), SandboxID: lease.SandboxID(), State: lease.State(), ExpiresAt: lease.ExpiresAt().UTC().Format("2006-01-02T15:04:05Z07:00"), Profile: profile})
}
func (s *server) getAccessLease(w http.ResponseWriter, r *http.Request) {
	if s.ingress == nil {
		writeError(w, errors.New("ingress unavailable"))
		return
	}
	lease, err := s.ingress.Leases.GetAccessLease(r.Context(), r.PathValue("lease"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, accessResponse{ID: lease.ID(), SandboxID: lease.SandboxID(), State: lease.State(), ExpiresAt: lease.ExpiresAt().UTC().Format("2006-01-02T15:04:05Z07:00")})
}
func (s *server) revokeAccessLease(w http.ResponseWriter, r *http.Request) {
	if s.ingress == nil {
		writeError(w, errors.New("ingress unavailable"))
		return
	}
	lease, err := s.ingress.Revoke(r.Context(), r.PathValue("lease"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, accessResponse{ID: lease.ID(), SandboxID: lease.SandboxID(), State: lease.State(), ExpiresAt: lease.ExpiresAt().UTC().Format("2006-01-02T15:04:05Z07:00")})
}

var _ = ingress.ErrHelperUnavailable

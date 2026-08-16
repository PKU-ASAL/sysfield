package api

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/ingress"
	"net/http"
	"time"
)

type profileEntry struct {
	LeaseID   string
	Profile   string
	ExpiresAt time.Time
}

type accessResponse struct {
	ID           string                `json:"id"`
	SandboxID    string                `json:"sandbox_id"`
	State        core.AccessLeaseState `json:"state"`
	ExpiresAt    string                `json:"expires_at"`
	ProfileToken string                `json:"profile_token,omitempty"`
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
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		writeError(w, err)
		return
	}
	token := base64.RawURLEncoding.EncodeToString(raw[:])
	s.profileMu.Lock()
	s.profiles[token] = profileEntry{LeaseID: lease.ID(), Profile: profile, ExpiresAt: lease.ExpiresAt()}
	s.profileMu.Unlock()
	writeJSON(w, http.StatusAccepted, accessResponse{ID: lease.ID(), SandboxID: lease.SandboxID(), State: lease.State(), ExpiresAt: lease.ExpiresAt().UTC().Format("2006-01-02T15:04:05Z07:00"), ProfileToken: token})
}

func (s *server) downloadAccessProfile(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	leaseID := r.PathValue("lease")
	s.profileMu.Lock()
	entry, ok := s.profiles[token]
	if ok {
		delete(s.profiles, token)
	}
	s.profileMu.Unlock()
	if !ok || entry.LeaseID != leaseID || time.Now().After(entry.ExpiresAt) {
		writeJSON(w, http.StatusGone, errorEnvelope{Code: "profile_unavailable", Message: "profile is expired or already consumed"})
		return
	}
	w.Header().Set("Content-Type", "application/wireguard")
	w.Header().Set("Content-Disposition", "attachment; filename=cyberfield.conf")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(entry.Profile))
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

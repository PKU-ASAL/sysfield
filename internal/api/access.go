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
	var lease core.AccessLease
	var profile string
	var err error
	if s.ingress.Intents != nil {
		lease, profile, err = s.ingress.CreateAsync(r.Context(), r.PathValue("sandbox"))
	} else {
		lease, _, profile, err = s.ingress.Create(r.Context(), r.PathValue("sandbox"))
	}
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
	if s.profileStore == nil {
		writeError(w, errors.New("profile store unavailable"))
		return
	}
	if err := s.profileStore.PutAccessProfile(r.Context(), token, lease.ID(), profile, lease.ExpiresAt()); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, accessResponse{ID: lease.ID(), SandboxID: lease.SandboxID(), State: lease.State(), ExpiresAt: lease.ExpiresAt().UTC().Format("2006-01-02T15:04:05Z07:00"), ProfileToken: token})
}

func (s *server) downloadAccessProfile(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	leaseID := r.PathValue("lease")
	if s.profileStore == nil {
		writeError(w, errors.New("profile store unavailable"))
		return
	}
	profile, err := s.profileStore.ConsumeAccessProfile(r.Context(), leaseID, token, time.Now().UTC())
	if err != nil {
		writeJSON(w, http.StatusGone, errorEnvelope{Code: "profile_unavailable", Message: "profile is expired or already consumed"})
		return
	}
	w.Header().Set("Content-Type", "application/wireguard")
	w.Header().Set("Content-Disposition", "attachment; filename=cyberfield.conf")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(profile))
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
	var lease core.AccessLease
	var err error
	if s.ingress.Intents != nil {
		lease, err = s.ingress.RevokeAsync(r.Context(), r.PathValue("lease"))
	} else {
		lease, err = s.ingress.Revoke(r.Context(), r.PathValue("lease"))
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, accessResponse{ID: lease.ID(), SandboxID: lease.SandboxID(), State: lease.State(), ExpiresAt: lease.ExpiresAt().UTC().Format("2006-01-02T15:04:05Z07:00")})
}

var _ = ingress.ErrHelperUnavailable

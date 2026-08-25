package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/access"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

type accessResponse struct {
	ID           string                  `json:"id"`
	SandboxID    string                  `json:"sandbox_id"`
	State        access.AccessLeaseState `json:"state"`
	ExpiresAt    string                  `json:"expires_at"`
	ProfileToken string                  `json:"profile_token,omitempty"`
}

func (s *server) createAccessLease(w http.ResponseWriter, r *http.Request) {
	if s.ingress == nil {
		writeError(w, errors.New("ingress unavailable"))
		return
	}
	lease, token, err := s.createAtomicAccessLease(r.Context(), r.PathValue("sandbox"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeSecretJSON(w, http.StatusAccepted, accessResponse{ID: lease.ID(), SandboxID: lease.SandboxID(), State: lease.State(), ExpiresAt: lease.ExpiresAt().UTC().Format("2006-01-02T15:04:05Z07:00"), ProfileToken: token})
}

func (s *server) createAtomicAccessLease(ctx context.Context, sandboxID string) (access.AccessLease, string, error) {
	if s.profileStore == nil {
		return access.AccessLease{}, "", errors.New("profile store unavailable")
	}
	profiles, ok := s.profileStore.(access.StagedAccessProfileStore)
	if !ok || s.ingress.Requests == nil {
		return access.AccessLease{}, "", errors.New("atomic access profile storage unavailable")
	}
	requests, ok := s.ingress.Requests.(access.AccessLeaseProfileRequestStore)
	if !ok {
		return access.AccessLease{}, "", errors.New("atomic access request storage unavailable")
	}
	for attempt := 0; attempt < 64; attempt++ {
		lease, profile, err := s.ingress.PrepareAsync(ctx, sandboxID)
		if err != nil {
			return access.AccessLease{}, "", err
		}
		token, err := newAccessProfileToken()
		if err != nil {
			return access.AccessLease{}, "", err
		}
		secretRef, err := profiles.StageAccessProfile(ctx, lease.ID(), token, profile)
		if err != nil {
			return access.AccessLease{}, "", err
		}
		request := access.AccessLeaseProfileRequest{
			Lease: lease,
			Job:   access.AccessJob{LeaseID: lease.ID(), SandboxID: lease.SandboxID(), Generation: lease.SandboxGeneration()},
			Profile: access.AccessProfileMetadata{
				TokenHash: accessProfileTokenHash(token), SecretRef: secretRef, ExpiresAt: lease.ExpiresAt(),
			},
		}
		writeErr := requests.CreateAccessLeaseProfileWithIntent(ctx, request)
		if writeErr == nil {
			return lease, token, nil
		}
		recovered, metadata, available, queryErr := requests.GetAccessLeaseProfile(ctx, lease.ID())
		if queryErr == nil && available && metadata.TokenHash == request.Profile.TokenHash && metadata.SecretRef == secretRef {
			return recovered, token, nil
		}
		if queryErr != nil && !errors.Is(queryErr, sandbox.ErrNotFound) {
			return access.AccessLease{}, "", errors.Join(writeErr, fmt.Errorf("verify ambiguous access request: %w", queryErr))
		}
		if deleteErr := profiles.DeleteAccessProfileSecret(ctx, secretRef); deleteErr != nil {
			return access.AccessLease{}, "", errors.Join(writeErr, deleteErr)
		}
		if !errors.Is(writeErr, sandbox.ErrAlreadyExists) {
			return access.AccessLease{}, "", writeErr
		}
	}
	return access.AccessLease{}, "", sandbox.ErrConflict
}

func newAccessProfileToken() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func accessProfileTokenHash(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func (s *server) downloadAccessProfile(w http.ResponseWriter, r *http.Request) {
	setSecretResponseHeaders(w)
	token := profileToken(r)
	leaseID := r.PathValue("lease")
	if token == "" {
		writeInvalid(w, profileTokenHeader+" header is required")
		return
	}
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
	var lease access.AccessLease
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

var _ = access.ErrHelperUnavailable

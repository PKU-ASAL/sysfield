package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/pku-asal/cyberfield/internal/core/access"
)

// contestantIdentity is the (campaign, team) pair carried in a signed contestant
// token, stashed into the request context by requireContestant.
type contestantIdentity struct {
	CampaignID string
	TeamID     string
}

type contestantKey struct{}

// signAdminToken mints the stateless admin token: "admin:<hmac>". The signature
// proves the holder knows the master key.
func signAdminToken(masterKey []byte) string {
	mac := hmac.New(sha256.New, masterKey)
	mac.Write([]byte("admin"))
	return "admin:" + hex.EncodeToString(mac.Sum(nil))
}

// verifyAdminToken reports whether token is a valid admin token (constant-time).
func verifyAdminToken(masterKey []byte, token string) bool {
	parts := strings.SplitN(token, ":", 2)
	if len(parts) != 2 || parts[0] != "admin" {
		return false
	}
	expected := signAdminToken(masterKey)
	expectedSig := expected[strings.LastIndex(expected, ":")+1:]
	return hmac.Equal([]byte(parts[1]), []byte(expectedSig))
}

// handleAdminLogin validates the configured administrator credentials and issues
// an admin session token.
func (s *Server) handleAdminLogin(w http.ResponseWriter, r *http.Request) {
	var req adminLoginRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Username != s.adminUser || req.Password != s.adminPass {
		writeError(w, http.StatusUnauthorized, errors.New("httpapi: invalid admin credentials"))
		return
	}
	writeJSON(w, http.StatusOK, adminLoginResult{Token: signAdminToken(s.masterKey), Role: "admin"})
}

// requireAdmin is a route-scoped auth wrapper for the admin-only endpoints.
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if bearerToken(r) == "" {
			a, err := s.browserSession(r)
			if err == nil && (a.User.Role == "admin" || a.User.Role == "super_admin") {
				if !s.validSessionWrite(r, a) {
					writeError(w, 403, errors.New("invalid CSRF token or origin"))
					return
				}
				next(w, r)
				return
			}
		}
		if !verifyAdminToken(s.masterKey, bearerToken(r)) {
			writeError(w, http.StatusUnauthorized, errors.New("httpapi: invalid or missing admin token"))
			return
		}
		next(w, r)
	}
}

// requireContestant is a route-scoped auth wrapper for the /v1/contestant/*
// endpoints. It validates the bearer token and stashes the identity in the
// request context; a missing/invalid token answers 401.
func (s *Server) requireContestant(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if bearerToken(r) == "" {
			a, err := s.browserSession(r)
			if err == nil && a.CampaignID != "" {
				if !s.validSessionWrite(r, a) {
					writeError(w, 403, errors.New("invalid CSRF token or origin"))
					return
				}
				memberships, err := s.oauth.store.Memberships(r.Context(), a.User.StudentID)
				if err == nil {
					for _, m := range memberships {
						if m.CampaignID == a.CampaignID && m.TeamID == a.TeamID {
							ctx := context.WithValue(r.Context(), contestantKey{}, contestantIdentity{CampaignID: a.CampaignID, TeamID: a.TeamID})
							next(w, r.WithContext(ctx))
							return
						}
					}
				}
			}
		}
		campaignID, teamID, ok := access.VerifyContestantToken(s.masterKey, bearerToken(r))
		if !ok {
			writeError(w, http.StatusUnauthorized, errors.New("httpapi: invalid or missing token"))
			return
		}
		ctx := context.WithValue(r.Context(), contestantKey{}, contestantIdentity{CampaignID: campaignID, TeamID: teamID})
		next(w, r.WithContext(ctx))
	}
}

// contestantFrom returns the identity requireContestant stashed in ctx.
func contestantFrom(ctx context.Context) contestantIdentity {
	id, _ := ctx.Value(contestantKey{}).(contestantIdentity)
	return id
}

func bearerToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	const prefix = "Bearer "
	if len(h) > len(prefix) && strings.EqualFold(h[:len(prefix)], prefix) {
		return strings.TrimSpace(h[len(prefix):])
	}
	return ""
}

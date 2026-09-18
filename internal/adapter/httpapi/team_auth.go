package httpapi

import (
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"mime"
	"net/http"
	"strings"
	"time"
)

const teamSessionCookie = "cyberfield_team_session"

func (s *Server) handleTeamJoin(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil || r.Header.Get("Origin") != s.oauth.origin {
		writeError(w, 403, errors.New("invalid login origin"))
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		writeError(w, 415, errors.New("JSON required"))
		return
	}

	if s.budget != nil && !s.budget.allow("team-login", 1000, time.Now()) {
		w.Header().Set("Retry-After", "60")
		writeError(w, 429, errors.New("login request limit exceeded"))
		return
	}
	if s.enrollment == nil {
		writeError(w, 503, errors.New("队伍登录尚未配置"))
		return
	}
	var req struct {
		Token string `json:"token"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil || len(req.Token) < 20 {
		writeError(w, 400, errors.New("请输入有效的队伍加入 token"))
		return
	}
	// The token is already a high-entropy opaque secret; only its hash crosses the storage boundary.
	hash := opaqueHash(req.Token)
	session := randomOpaque()
	var enrollment postgres.TeamEnrollment
	if strings.HasPrefix(req.Token, "cf_team_") {
		if redeemer, ok := s.enrollment.(interface {
			RedeemTeamToken(context.Context, string, string) (postgres.TeamEnrollment, error)
		}); ok {
			enrollment, err = redeemer.RedeemTeamToken(r.Context(), hash, opaqueHash(session))
		} else {
			err = postgres.ErrNotFound
		}
	} else {
		enrollment, err = s.enrollment.Redeem(r.Context(), hash, opaqueHash(session))
	}
	if err != nil {
		if errors.Is(err, postgres.ErrNotFound) {
			writeError(w, 401, errors.New("token 无效、已使用或已过期"))
		} else {
			writeError(w, 503, errors.New("队伍登录暂不可用"))
		}
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, MaxAge: -1, Secure: s.oauth != nil && s.oauth.secure, SameSite: http.SameSiteLaxMode})

	http.SetCookie(w, &http.Cookie{Name: teamSessionCookie, Value: session, Path: "/", HttpOnly: true, Secure: s.oauth != nil && s.oauth.secure, SameSite: http.SameSiteLaxMode, MaxAge: max(0, int(time.Until(enrollment.ExpiresAt).Seconds()))})
	writeJSON(w, 200, map[string]string{"campaign_id": enrollment.CampaignID, "team_id": enrollment.TeamID})
}
func (s *Server) handleTeamLogout(w http.ResponseWriter, r *http.Request) {
	if s.enrollment != nil {
		if c, e := r.Cookie(teamSessionCookie); e == nil {
			if !s.validTeamWrite(r, opaqueHash(c.Value)) {
				writeError(w, 403, errors.New("请求来源或校验令牌无效"))
				return
			}
			if err := s.enrollment.RevokeSession(r.Context(), opaqueHash(c.Value)); err != nil {
				writeError(w, 503, errors.New("退出失败，请重试"))
				return
			}
		}
	}
	http.SetCookie(w, &http.Cookie{Name: teamSessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.oauth != nil && s.oauth.secure, SameSite: http.SameSiteLaxMode})
	w.WriteHeader(http.StatusNoContent)
}
func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (s *Server) validTeamWrite(r *http.Request, hash string) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	return s.oauth != nil && r.Header.Get("Origin") == s.oauth.origin && hmac.Equal([]byte(r.Header.Get("X-CSRF-Token")), []byte(s.csrfToken(hash)))
}

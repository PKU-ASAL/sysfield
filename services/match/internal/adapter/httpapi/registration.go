package httpapi

import (
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"mime"
	"net/http"
	"time"
)

// WithLocalRegistration controls self-service password registration only.
// Existing accounts, OIDC and administrator-created team invitations are independent.
func (s *Server) WithLocalRegistration(enabled bool) {
	s.localRegistrationDisabled = !enabled
}

func (s *Server) handleLocalRegister(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.localRegistrationDisabled {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "当前未开放自助注册，请联系管理员", "code": "registration_disabled"})
		return
	}
	store, ok := s.local.(browserauth.Registration)
	if !ok {
		writeError(w, 503, errors.New("注册暂不可用"))
		return
	}
	if s.authOrigin() == "" || r.Header.Get("Origin") != s.authOrigin() {
		writeError(w, 403, errors.New("invalid registration origin"))
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		writeError(w, 415, errors.New("JSON required"))
		return
	}
	if s.budget != nil && !s.budget.allow("local-register:"+requestPeer(r), 10, time.Now()) {
		w.Header().Set("Retry-After", "60")
		writeError(w, 429, errors.New("注册过于频繁"))
		return
	}
	var in struct {
		Username   string `json:"username"`
		Password   string `json:"password"`
		Invitation string `json:"invitation"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		writeError(w, 400, errors.New("注册参数无效"))
		return
	}
	user, err := store.Register(r.Context(), in.Username, in.Password, in.Invitation)
	if err != nil {
		if errors.Is(err, browserauth.ErrRegistration) || errors.Is(err, browserauth.ErrInvalidLocalPassword) {
			writeError(w, 400, errors.New("注册失败，请检查用户名、密码或邀请码"))
		} else {
			writeError(w, 503, errors.New("注册暂不可用"))
		}
		return
	}
	writeJSON(w, 201, map[string]string{"status": user.Status})
}
func (s *Server) handleIssueRegistrationInvite(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	actor, ok := s.requireBrowserWrite(w, r)
	if !ok {
		return
	}
	if actor.User.Status != "approved" || (actor.User.Role != "admin" && actor.User.Role != "super_admin") {
		writeError(w, 403, errors.New("administrator required"))
		return
	}
	store, ok := s.local.(browserauth.Registration)
	if !ok {
		writeError(w, 503, errors.New("邀请码服务暂不可用"))
		return
	}
	expires := time.Now().Add(24 * time.Hour)
	code, err := store.IssueRegistrationInvite(r.Context(), actor.User.ID, expires)
	if err != nil {
		writeError(w, 503, errors.New("无法签发邀请码"))
		return
	}
	writeJSON(w, 201, map[string]any{"invitation": code, "expires_at": expires})
}

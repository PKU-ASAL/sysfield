package httpapi

import (
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/browserauth"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
)

// WithLocal uses the same browser-session and CSRF machinery as OIDC.
func (s *Server) WithLocal(origin string, sessions browserauth.Sessions, credentials browserauth.LocalCredentials) {
	s.authMode = "local"
	s.origin = origin
	s.secure = len(origin) >= 8 && origin[:8] == "https://"
	s.sessions = sessions
	s.local = credentials
	s.authentication.Origin = origin
}

func (s *Server) handleLocalLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.local == nil || s.sessions == nil {
		writeError(w, 503, errors.New("local login unavailable"))
		return
	}
	if s.origin == "" || r.Header.Get("Origin") != s.origin {
		writeError(w, 403, errors.New("invalid login origin"))
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		writeError(w, 415, errors.New("JSON required"))
		return
	}
	if s.budget != nil && !s.budget.allow("local-login", 20, time.Now()) {
		w.Header().Set("Retry-After", "60")
		writeError(w, 429, errors.New("login request limit exceeded"))
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil || len(in.Username) > 32 || len(in.Password) > 1024 {
		writeError(w, 400, errors.New("invalid login request"))
		return
	}
	user, err := s.local.Login(r.Context(), in.Username, in.Password)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			writeError(w, 401, userError("用户名或密码无效"))
		} else {
			writeError(w, 503, userError("登录暂不可用"))
		}
		return
	}
	if user.Status == "suspended" || (!user.PasswordAccount && s.authMode != "local") {
		writeError(w, 401, errors.New("用户名或密码无效"))
		return
	}
	mode := "password"
	if !user.PasswordAccount {
		mode = "local"
	}
	raw := randomOpaque()
	session := browserauth.Session{TokenHash: opaqueHash(raw), User: user, Mode: mode, ExpiresAt: time.Now().Add(8 * time.Hour)}
	if err := s.sessions.SaveSession(r.Context(), session); err != nil {
		writeError(w, 503, userError("登录暂不可用"))
		return
	}
	// A concurrent password change may have revoked sessions after the first
	// check but before this insert. Recheck after insertion so either this
	// login is rejected or the password change removes its session.
	if _, err := s.local.Login(r.Context(), in.Username, in.Password); err != nil {
		_ = s.sessions.DeleteSession(r.Context(), session.TokenHash)
		if errors.Is(err, query.ErrNotFound) {
			writeError(w, 401, userError("用户名或密码无效"))
		} else {
			writeError(w, 503, userError("登录暂不可用"))
		}
		return
	}
	if previous, e := r.Cookie(sessionCookie); e == nil {
		_ = s.sessions.DeleteSession(r.Context(), opaqueHash(previous.Value))
	}
	s.setAuthCookie(w, teamSessionCookie, "", -1)
	s.setAuthCookie(w, sessionCookie, raw, 8*3600)
	redirect := "/auth/continue"
	if user.Role == "admin" || user.Role == "super_admin" {
		redirect = "/admin"
	}
	writeJSON(w, 200, map[string]string{"redirect": redirect})
}

func (s *Server) handleLocalPasswordChange(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.local == nil {
		writeError(w, 404, errors.New("unavailable"))
		return
	}
	session, ok := s.requireBrowserWrite(w, r)
	if !ok {
		return
	}
	if session.Mode != "local" && session.Mode != "password" {
		writeError(w, 403, errors.New("permission denied"))
		return
	}
	var in struct {
		CurrentPassword string `json:"current_password"`
		NewPassword     string `json:"new_password"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		writeError(w, 400, errors.New("invalid request"))
		return
	}
	err := s.local.ChangePassword(r.Context(), session.User.Name, in.CurrentPassword, in.NewPassword)
	if err != nil {
		if errors.Is(err, query.ErrNotFound) {
			writeError(w, 400, userError("当前密码不正确"))
		} else if errors.Is(err, browserauth.ErrInvalidLocalPassword) {
			writeError(w, 400, userError("新密码长度须在 16 至 1024 字节之间"))
		} else {
			writeError(w, 503, userError("密码更新暂不可用"))
		}
		return
	}
	s.setAuthCookie(w, sessionCookie, "", -1)
	w.WriteHeader(204)
}

func ValidLocalOrigin(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" || (u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"))) {
		return errors.New("SYSFIELD_AUTH_ORIGIN must be an HTTPS origin or loopback HTTP origin")
	}
	return nil
}

// WithLocalAccounts enables ordinary password accounts alongside configured OIDC.
func (s *Server) WithLocalAccounts(credentials browserauth.LocalCredentials) { s.local = credentials }

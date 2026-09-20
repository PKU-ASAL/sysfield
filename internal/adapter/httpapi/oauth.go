package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/adapter/uaaa"
	"github.com/pku-asal/cyberfield/internal/app/buildcampaign"
)

const sessionCookie = "cyberfield_session"
const flowCookie = "cyberfield_oauth_flow"

type oauthProvider interface {
	AuthorizationURL(string, string, string) string
	Exchange(context.Context, string, string, string) (uaaa.Profile, error)
}
type oauthStore interface {
	SaveFlow(context.Context, postgres.AuthFlow) error
	ConsumeFlow(context.Context, string, string) (postgres.AuthFlow, error)
	LoginUser(context.Context, string, string, string, string, string, json.RawMessage, string) (postgres.AuthUser, error)
	SaveSession(context.Context, postgres.AuthSession) error
	Session(context.Context, string) (postgres.AuthSession, error)
	DeleteSession(context.Context, string) error
	Memberships(context.Context, string) ([]postgres.AuthMembership, error)
	SelectMembership(context.Context, string, string, string) error
	FindAccessCampaign(context.Context, string) (string, error)
	AllowJoinAttempt(context.Context, string) (bool, error)
}
type browserSessions interface {
	SaveSession(context.Context, postgres.AuthSession) error
	Session(context.Context, string) (postgres.AuthSession, error)
	DeleteSession(context.Context, string) error
	Memberships(context.Context, string) ([]postgres.AuthMembership, error)
	SelectMembership(context.Context, string, string, string) error
}
type oauthRuntime struct {
	config   uaaa.Config
	provider oauthProvider
	store    oauthStore
	origin   string
	secure   bool
}

func (s *Server) WithOAuth(ctx context.Context, cfg uaaa.Config, store oauthStore) error {
	if len(s.masterKey) < 32 {
		return errors.New("OAuth requires CYBERFIELD_MASTER_KEY of at least 32 bytes")
	}
	provider, err := uaaa.New(ctx, cfg)
	if err != nil {
		return err
	}
	u, _ := url.Parse(cfg.RedirectURL)
	s.oauth = &oauthRuntime{config: cfg, provider: provider, store: store, origin: u.Scheme + "://" + u.Host, secure: u.Scheme == "https"}
	s.sessions = store
	s.authMode = "oidc"
	s.origin = s.oauth.origin
	s.secure = s.oauth.secure
	s.authentication.Origin = s.oauth.origin
	return nil
}
func randomOpaque() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func opaqueHash(v string) string { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:]) }
func (s *Server) setAuthCookie(w http.ResponseWriter, name, value string, seconds int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: s.secure, SameSite: http.SameSiteLaxMode, MaxAge: seconds})
}
func (s *Server) sessionStore() browserSessions {
	if s.sessions != nil {
		return s.sessions
	}
	if s.oauth != nil {
		return s.oauth.store
	}
	return nil
}
func (s *Server) sessionMode() string {
	if s.authMode != "" {
		return s.authMode
	}
	if s.oauth != nil {
		return "oidc"
	}
	return ""
}
func (s *Server) authOrigin() string {
	if s.origin != "" {
		return s.origin
	}
	if s.oauth != nil {
		return s.oauth.origin
	}
	return ""
}
func (s *Server) authSecure() bool { return s.secure || s.oauth != nil && s.oauth.secure }
func safeReturnTo(v string) string {
	u, err := url.Parse(v)
	if err != nil || u.IsAbs() || u.Host != "" || strings.ContainsAny(v, "\\\r\n") || strings.HasPrefix(v, "//") {
		return ""
	}
	if u.Path == "/" || u.Path == "/admin" || strings.HasPrefix(u.Path, "/admin/") || strings.HasPrefix(u.Path, "/campaigns/") {
		return u.RequestURI()
	}
	return ""
}
func (s *Server) handleOAuthLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.oauth == nil {
		writeError(w, 503, errors.New("统一认证尚未配置"))
		return
	}
	state, browser, nonce, verifier := randomOpaque(), randomOpaque(), randomOpaque(), randomOpaque()
	f := postgres.AuthFlow{StateHash: opaqueHash(state), BrowserHash: opaqueHash(browser), Nonce: nonce, Verifier: verifier, ReturnTo: safeReturnTo(r.URL.Query().Get("return_to")), ExpiresAt: time.Now().Add(10 * time.Minute)}
	if err := s.oauth.store.SaveFlow(r.Context(), f); err != nil {
		writeError(w, 500, errors.New("无法创建登录请求"))
		return
	}
	s.setAuthCookie(w, flowCookie, browser, 600)
	http.Redirect(w, r, s.oauth.provider.AuthorizationURL(state, nonce, verifier), http.StatusFound)
}
func (s *Server) handleOAuthCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	fail := func(code string) { http.Redirect(w, r, "/auth/continue?error="+code, http.StatusSeeOther) }
	if s.oauth == nil {
		fail("unavailable")
		return
	}
	cookie, err := r.Cookie(flowCookie)
	if err != nil || cookie.Value == "" || r.URL.Query().Get("state") == "" {
		fail("expired")
		return
	}
	f, err := s.oauth.store.ConsumeFlow(r.Context(), opaqueHash(r.URL.Query().Get("state")), opaqueHash(cookie.Value))
	if err != nil {
		fail("expired")
		return
	}
	s.setAuthCookie(w, flowCookie, "", -1)
	if r.URL.Query().Get("error") != "" {
		fail("denied")
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		fail("invalid")
		return
	}
	profile, err := s.oauth.provider.Exchange(r.Context(), code, f.Verifier, f.Nonce)
	if err != nil {
		fail("identity")
		return
	}
	user, err := s.oauth.store.LoginUser(r.Context(), s.oauth.config.Issuer, profile.Subject, profile.StudentID, profile.Name, profile.Email, profile.Raw, s.oauth.config.SuperAdminStudentID)
	if err != nil {
		fail("account")
		return
	}
	token := randomOpaque()
	session := postgres.AuthSession{TokenHash: opaqueHash(token), User: user, ExpiresAt: time.Now().Add(8 * time.Hour)}
	if err = s.oauth.store.SaveSession(r.Context(), session); err != nil {
		fail("unavailable")
		return
	}
	if old, e := r.Cookie(sessionCookie); e == nil {
		_ = s.oauth.store.DeleteSession(r.Context(), opaqueHash(old.Value))
	}
	s.setAuthCookie(w, teamSessionCookie, "", -1)
	s.setAuthCookie(w, sessionCookie, token, 8*3600)
	target := "/auth/continue"
	if f.ReturnTo != "" {
		target += "?return_to=" + url.QueryEscape(f.ReturnTo)
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}
func (s *Server) browserSession(r *http.Request) (postgres.AuthSession, error) {
	store := s.sessionStore()
	if store == nil {
		return postgres.AuthSession{}, postgres.ErrNotFound
	}
	cookie, err := r.Cookie(sessionCookie)
	if err != nil || cookie.Value == "" {
		return postgres.AuthSession{}, postgres.ErrNotFound
	}
	a, err := store.Session(r.Context(), opaqueHash(cookie.Value))
	if err == nil && a.Mode != s.sessionMode() {
		return postgres.AuthSession{}, postgres.ErrNotFound
	}
	return a, err
}
func (s *Server) csrfToken(hash string) string { return authentication.CSRF(s.masterKey, hash) }
func (s *Server) validSessionWrite(r *http.Request, a postgres.AuthSession) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return true
	}
	return s.authOrigin() != "" && r.Header.Get("Origin") == s.authOrigin() && hmac.Equal([]byte(r.Header.Get("X-CSRF-Token")), []byte(s.csrfToken(a.TokenHash)))
}
func (s *Server) handleAuthSession(w http.ResponseWriter, r *http.Request) {
	if _, ue := r.Cookie(sessionCookie); ue == nil {
		if _, te := r.Cookie(teamSessionCookie); te == nil {
			for _, name := range []string{sessionCookie, teamSessionCookie} {
				http.SetCookie(w, &http.Cookie{Name: name, Path: "/", MaxAge: -1, HttpOnly: true, Secure: s.authSecure(), SameSite: http.SameSiteLaxMode})
			}
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, 200, map[string]any{"enabled": s.sessionMode() != "", "mode": s.sessionMode(), "user": nil})
			return
		}
	}

	w.Header().Set("Cache-Control", "no-store")
	a, err := s.browserSession(r)
	if errors.Is(err, postgres.ErrNotFound) {
		if _, cookieErr := r.Cookie(sessionCookie); cookieErr == nil {
			writeJSON(w, 200, map[string]any{"enabled": s.sessionMode() != "", "mode": s.sessionMode(), "user": nil})
			return
		}
		if c, cookieErr := r.Cookie(teamSessionCookie); cookieErr == nil && s.enrollment != nil {
			team, sessionErr := s.enrollment.Session(r.Context(), opaqueHash(c.Value))
			if sessionErr != nil && !errors.Is(sessionErr, postgres.ErrNotFound) {
				writeError(w, 503, errors.New("无法读取登录状态"))
				return
			}
			if sessionErr == nil {
				writeJSON(w, 200, map[string]any{"enabled": true, "mode": s.sessionMode(), "user": map[string]string{"id": "team:" + team.TeamID, "name": team.TeamID, "role": "contestant"}, "memberships": []any{}, "selected": map[string]string{"campaign_id": team.CampaignID, "team_id": team.TeamID, "team_name": team.TeamID}, "csrf_token": s.csrfToken(opaqueHash(c.Value))})
				return
			}
		}
		writeJSON(w, 200, map[string]any{"enabled": s.sessionMode() != "", "mode": s.sessionMode(), "user": nil})
		return
	}
	if err != nil {
		writeError(w, 503, errors.New("无法读取登录状态"))
		return
	}
	memberships, err := s.sessionStore().Memberships(r.Context(), a.User.ID)
	if err != nil {
		writeError(w, 503, errors.New("无法读取参赛信息"))
		return
	}
	var selected *postgres.AuthMembership
	for _, m := range memberships {
		if m.CampaignID == a.CampaignID && m.TeamID == a.TeamID {
			copy := m
			selected = &copy
			break
		}
	}
	writeJSON(w, 200, map[string]any{"enabled": true, "mode": s.sessionMode(), "user": a.User, "memberships": memberships, "selected": selected, "csrf_token": s.csrfToken(a.TokenHash)})
}
func (s *Server) requireBrowserWrite(w http.ResponseWriter, r *http.Request) (postgres.AuthSession, bool) {
	a, err := s.browserSession(r)
	if err != nil {
		writeError(w, 401, errors.New("请先登录"))
		return a, false
	}
	if !s.validSessionWrite(r, a) {
		writeError(w, 403, errors.New("请求来源或校验令牌无效，请刷新页面"))
		return a, false
	}
	return a, true
}
func (s *Server) handleAuthSelect(w http.ResponseWriter, r *http.Request) {
	a, ok := s.requireBrowserWrite(w, r)
	if !ok {
		return
	}
	var req struct {
		CampaignID string `json:"campaign_id"`
		TeamID     string `json:"team_id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil {
		writeError(w, 400, errors.New("比赛参数无效"))
		return
	}
	memberships, err := s.sessionStore().Memberships(r.Context(), a.User.ID)
	if err != nil {
		writeError(w, 503, errors.New("无法读取参赛信息"))
		return
	}
	var member *postgres.AuthMembership
	for _, m := range memberships {
		if m.CampaignID == req.CampaignID && m.TeamID == req.TeamID {
			copy := m
			member = &copy
			break
		}
	}
	if member == nil {
		writeError(w, 403, errors.New("当前账号未加入这支队伍"))
		return
	}
	if err := s.sessionStore().SelectMembership(r.Context(), a.TokenHash, req.CampaignID, req.TeamID); err != nil {
		writeError(w, 403, errors.New("当前账号未加入这支队伍"))
		return
	}
	writeJSON(w, 200, map[string]string{"redirect": "/campaigns/" + url.PathEscape(req.CampaignID) + "/challenges"})
}
func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	a, ok := s.requireBrowserWrite(w, r)
	if !ok {
		return
	}
	if err := s.sessionStore().DeleteSession(r.Context(), a.TokenHash); err != nil {
		writeError(w, 500, errors.New("退出失败，请重试"))
		return
	}
	s.setAuthCookie(w, sessionCookie, "", -1)
	w.WriteHeader(http.StatusNoContent)
}
func (s *Server) handleOAuthJoin(w http.ResponseWriter, r *http.Request) {
	if s.oauth == nil {
		writeError(w, http.StatusConflict, errors.New("OIDC join is unavailable in local mode"))
		return
	}
	a, ok := s.requireBrowserWrite(w, r)
	if !ok {
		return
	}
	allowed, err := s.oauth.store.AllowJoinAttempt(r.Context(), a.TokenHash)
	if err != nil {
		writeError(w, 500, errors.New("暂时无法验证比赛码"))
		return
	}
	if !allowed {
		writeError(w, 429, errors.New("尝试过于频繁，请一分钟后重试"))
		return
	}
	var req struct {
		AccessCode string `json:"access_code"`
		CampaignID string `json:"campaign_id"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req) != nil {
		writeError(w, 400, errors.New("比赛码参数无效"))
		return
	}
	id, err := s.oauth.store.FindAccessCampaign(r.Context(), accessCodeHash(strings.ToLower(strings.TrimSpace(req.AccessCode))))
	if err != nil || (req.CampaignID != "" && id != req.CampaignID) {
		writeError(w, 400, errors.New("比赛码无效或比赛已结束"))
		return
	}
	memberships, err := s.oauth.store.Memberships(r.Context(), a.User.ID)
	if err != nil {
		writeError(w, 500, errors.New("无法读取参赛信息"))
		return
	}
	teamID := ""
	for _, m := range memberships {
		if m.CampaignID == id {
			teamID = m.TeamID
			break
		}
	}
	if teamID == "" {
		result, err := s.builder.AddTeam(r.Context(), s.masterKey, buildcampaign.AddTeamInput{CampaignID: id, TeamID: a.User.StudentID, StudentID: a.User.StudentID, Issuer: s.oauth.config.Issuer, Name: a.User.Name, ReadyDeadlineAt: time.Now().Add(addTeamReadyTTL)})
		if err != nil {
			writeError(w, 409, errors.New("无法加入比赛，比赛可能已满，请联系管理员"))
			return
		}
		teamID = result.TeamID
	}
	// SelectMembership verifies the student's actual binding, including team-ID collision cases.
	if err := s.oauth.store.SelectMembership(r.Context(), a.TokenHash, id, teamID); err != nil {
		writeError(w, 403, errors.New("队伍身份绑定冲突，请联系管理员"))
		return
	}
	writeJSON(w, 200, map[string]string{"redirect": "/campaigns/" + url.PathEscape(id) + "/challenges"})
}

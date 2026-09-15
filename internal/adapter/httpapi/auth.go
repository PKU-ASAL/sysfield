package httpapi

import (
	"context"
	"errors"
	"net/http"
)

type contestantIdentity struct{ CampaignID, TeamID string }
type contestantKey struct{}

// Browser authorization has one source: a revocable OAuth session, with roles
// and membership read from storage. Caller-supplied bearer tokens are never used.
func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, err := s.browserSession(r)
		if err != nil || (a.User.Role != "admin" && a.User.Role != "super_admin") {
			writeError(w, 401, errors.New("请使用管理员账号统一认证登录"))
			return
		}
		if !s.validSessionWrite(r, a) {
			writeError(w, 403, errors.New("invalid CSRF token or origin"))
			return
		}
		next(w, r)
	}
}
func (s *Server) requireContestant(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, err := s.browserSession(r)
		if err != nil {
			if c, cookieErr := r.Cookie(teamSessionCookie); cookieErr == nil && s.enrollment != nil {
				team, sessionErr := s.enrollment.Session(r.Context(), opaqueHash(c.Value))
				if sessionErr == nil {
					if !s.validTeamWrite(r, opaqueHash(c.Value)) {
						writeError(w, 403, errors.New("请求来源或校验令牌无效"))
						return
					}
					ctx := context.WithValue(r.Context(), contestantKey{}, contestantIdentity{CampaignID: team.CampaignID, TeamID: team.TeamID})
					next(w, r.WithContext(ctx))
					return
				}
			}
			writeError(w, 401, errors.New("请统一认证登录或输入队伍 token"))
			return
		}
		if a.CampaignID == "" {
			writeError(w, 401, errors.New("请先选择比赛"))
			return
		}
		if !s.validSessionWrite(r, a) {
			writeError(w, 403, errors.New("invalid CSRF token or origin"))
			return
		}
		memberships, err := s.oauth.store.Memberships(r.Context(), a.User.StudentID)
		if err != nil {
			writeError(w, 503, errors.New("无法读取参赛权限"))
			return
		}
		for _, m := range memberships {
			if m.CampaignID == a.CampaignID && m.TeamID == a.TeamID {
				ctx := context.WithValue(r.Context(), contestantKey{}, contestantIdentity{CampaignID: a.CampaignID, TeamID: a.TeamID})
				next(w, r.WithContext(ctx))
				return
			}
		}
		writeError(w, 401, errors.New("当前参赛资格已失效"))
	}
}
func contestantFrom(ctx context.Context) contestantIdentity {
	id, _ := ctx.Value(contestantKey{}).(contestantIdentity)
	return id
}

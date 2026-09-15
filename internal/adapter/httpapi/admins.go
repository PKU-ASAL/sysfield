package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
)

func (s *Server) requireSuperAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, e := s.browserSession(r)
		if e != nil || a.User.Role != "super_admin" {
			writeError(w, 401, errors.New("仅超级管理员可管理管理员"))
			return
		}
		if !s.validSessionWrite(r, a) {
			writeError(w, 403, errors.New("请求来源或校验令牌无效"))
			return
		}
		next(w, r)
	}
}
func (s *Server) handleListAdmins(w http.ResponseWriter, r *http.Request) {
	if s.admins == nil {
		writeError(w, 503, errors.New("管理员服务未配置"))
		return
	}
	v, e := s.admins.List(r.Context())
	if e != nil {
		writeError(w, 500, e)
		return
	}
	writeJSON(w, 200, map[string]any{"admins": v})
}
func (s *Server) handleInviteAdmin(w http.ResponseWriter, r *http.Request) {
	if s.admins == nil {
		writeError(w, 503, errors.New("管理员服务未配置"))
		return
	}
	a, e := s.browserSession(r)
	if e != nil {
		writeError(w, 401, e)
		return
	}
	var in struct {
		StudentID string `json:"student_id"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.StudentID == "" {
		writeError(w, 400, errors.New("学号不能为空"))
		return
	}
	if e = s.admins.Invite(r.Context(), in.StudentID, a.User.StudentID); e != nil {
		writeError(w, 500, e)
		return
	}
	writeJSON(w, 201, map[string]string{"student_id": in.StudentID, "status": "pending"})
}
func (s *Server) handleRevokeAdmin(w http.ResponseWriter, r *http.Request) {
	if s.admins == nil {
		writeError(w, 503, errors.New("管理员服务未配置"))
		return
	}
	if e := s.admins.Revoke(r.Context(), r.PathValue("student_id")); e != nil {
		writeError(w, 500, e)
		return
	}
	w.WriteHeader(204)
}

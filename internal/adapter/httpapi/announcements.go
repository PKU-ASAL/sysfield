package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
)

func (s *Server) handleListAnnouncements(w http.ResponseWriter, r *http.Request) {
	if s.announcements == nil {
		writeError(w, 503, errors.New("公告服务未配置"))
		return
	}
	v, e := s.announcements.List(r.Context(), r.PathValue("campaign_id"), true)
	if e != nil {
		writeError(w, 500, e)
		return
	}
	writeJSON(w, 200, map[string]any{"announcements": v})
}
func (s *Server) handleListContestantAnnouncements(w http.ResponseWriter, r *http.Request) {
	if contestantFrom(r.Context()).CampaignID != r.PathValue("campaign_id") {
		writeError(w, 403, errors.New("无权查看其他比赛的公告"))
		return
	}
	if s.announcements == nil {
		writeError(w, 503, errors.New("公告服务未配置"))
		return
	}
	v, e := s.announcements.List(r.Context(), r.PathValue("campaign_id"), false)
	if e != nil {
		writeError(w, 500, e)
		return
	}
	writeJSON(w, 200, map[string]any{"announcements": v})
}
func (s *Server) handleCreateAnnouncement(w http.ResponseWriter, r *http.Request) {
	if s.announcements == nil {
		writeError(w, 503, errors.New("公告服务未配置"))
		return
	}
	a, err := s.browserSession(r)
	if err != nil {
		writeError(w, 401, errors.New("请先登录"))
		return
	}
	var in struct {
		Title, Content string
		Pinned         bool
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 22000)).Decode(&in) != nil || strings.TrimSpace(in.Title) == "" || strings.TrimSpace(in.Content) == "" {
		writeError(w, 400, errors.New("公告标题和内容不能为空"))
		return
	}
	x, e := s.announcements.Create(r.Context(), r.PathValue("campaign_id"), in.Title, in.Content, a.User.StudentID, in.Pinned)
	if e != nil {
		writeError(w, 500, e)
		return
	}
	writeJSON(w, 201, x)
}

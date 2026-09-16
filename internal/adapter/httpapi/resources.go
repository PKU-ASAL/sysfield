package httpapi

import (
	"context"
	"errors"
	"github.com/pku-asal/cyberfield/internal/adapter/dashboards"
	"net/http"
	"time"
)

type resourceSource interface {
	Resources(context.Context) (map[string]*float64, error)
}

func (s *Server) handlePlatformResources(w http.ResponseWriter, r *http.Request) {
	source, ok := s.sla.(resourceSource)
	if !ok {
		writeError(w, 503, errors.New("平台指标未配置"))
		return
	}
	values, err := source.Resources(r.Context())
	if err != nil {
		writeError(w, 502, errors.New("无法读取平台指标"))
		return
	}
	writeJSON(w, 200, values)
}

func (s *Server) handleResourceUsage(w http.ResponseWriter, r *http.Request) {
	source, ok := s.sla.(interface {
		Usage(context.Context, string) ([]dashboards.ResourceUsage, error)
	})
	if !ok {
		writeError(w, 503, errors.New("资源采样未配置"))
		return
	}
	rows, err := source.Usage(r.Context(), r.URL.Query().Get("campaign_id"))
	if err != nil {
		writeError(w, 502, errors.New("无法读取资源采样"))
		return
	}
	writeJSON(w, 200, map[string]any{"nodes": rows})
}

func (s *Server) handleResourceHistory(w http.ResponseWriter, r *http.Request) {
	source, ok := s.sla.(interface {
		UsageHistory(context.Context, string, string, string, time.Time, time.Time) (dashboards.UsageHistory, error)
	})
	if !ok {
		writeError(w, 503, errors.New("资源历史未配置"))
		return
	}
	end := time.Now().UTC().Truncate(30 * time.Second)
	start := end.Add(-time.Hour)
	if raw := r.URL.Query().Get("start"); raw != "" {
		var err error
		start, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, 400, errors.New("开始时间无效"))
			return
		}
	}
	if raw := r.URL.Query().Get("end"); raw != "" {
		var err error
		end, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, 400, errors.New("结束时间无效"))
			return
		}
	}
	if !end.After(start) || end.Sub(start) > 24*time.Hour || end.After(time.Now().Add(time.Minute)) {
		writeError(w, 400, errors.New("查询范围须在24小时以内"))
		return
	}
	data, err := source.UsageHistory(r.Context(), r.URL.Query().Get("campaign_id"), r.URL.Query().Get("team_id"), r.URL.Query().Get("assignment_id"), start, end)
	if err != nil {
		writeError(w, 502, errors.New("无法查询资源历史"))
		return
	}
	writeJSON(w, 200, data)
}

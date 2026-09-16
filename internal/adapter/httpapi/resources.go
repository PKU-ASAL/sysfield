package httpapi

import (
	"context"
	"errors"
	"github.com/pku-asal/cyberfield/internal/adapter/dashboards"
	"net/http"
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

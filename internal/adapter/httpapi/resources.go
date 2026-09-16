package httpapi

import (
	"context"
	"errors"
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

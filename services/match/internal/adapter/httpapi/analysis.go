package httpapi

import (
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/analysisquery"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/authorization"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"net/http"
	"strconv"
)

func (s *Server) handleAnalysisDirectory(w http.ResponseWriter, r *http.Request) {
	campaignID := r.PathValue("campaign_id")
	p := authentication.Principal(r.Context())
	if !p.IsAdmin() && !authorization.CanAnalyzeObservations(p, campaignID) {
		writeSecurityError(w, identity.ErrForbidden)
		return
	}
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		var e error
		limit, e = strconv.Atoi(v)
		if e != nil || limit < 1 || limit > 100 {
			writeError(w, 400, errors.New("invalid limit"))
			return
		}
	}
	after := r.URL.Query().Get("after")
	if len(after) > 128 {
		writeError(w, 400, errors.New("invalid cursor"))
		return
	}
	reader, ok := s.assignments.(analysisquery.Reader)
	if !ok {
		writeError(w, 503, errors.New("analysis directory unavailable"))
		return
	}
	page, err := reader.ListAnalysisEnvironments(r.Context(), campaignID, after, limit)
	if err != nil {
		writeError(w, 503, errors.New("analysis directory unavailable"))
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, page)
}

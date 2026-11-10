package httpapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

var submissionCursor = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func (s *Server) handleSubmissions(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.submissions == nil {
		writeError(w, 503, errors.New("submission audit unavailable"))
		return
	}
	before := r.URL.Query().Get("before")
	limit := 50
	if before != "" && !submissionCursor.MatchString(before) {
		writeError(w, 400, errors.New("invalid cursor"))
		return
	}
	if raw := r.URL.Query().Get("limit"); raw != "" {
		var err error
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 100 {
			writeError(w, 400, errors.New("invalid limit"))
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	page, err := s.submissions.List(ctx, r.PathValue("campaign_id"), r.URL.Query().Get("team_id"), before, limit)
	if err != nil {
		writeError(w, 503, errors.New("submission audit unavailable"))
		return
	}
	writeJSON(w, 200, page)
}

func (s *Server) handleSubmissionPressure(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if s.admission == nil {
		writeError(w, 503, errors.New("admission unavailable"))
		return
	}
	writeJSON(w, 200, s.admission.snapshot())
}

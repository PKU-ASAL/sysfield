package httpapi

import (
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	bs "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/adjustedscoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"io"
	"net/http"
	"strconv"
	"time"
)

func bscoreError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, bs.ErrInvalid):
		writeError(w, 400, e)
	case errors.Is(e, bs.ErrTargetContext):
		writeJSON(w, http.StatusConflict, map[string]string{"error": bs.ErrTargetContext.Error()})
	case errors.Is(e, bs.ErrConflict), errors.Is(e, bs.ErrClosed):
		writeError(w, 409, e)
	default:
		writeSecurityError(w, e)
	}
}
func readBScoreJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		writeError(w, 400, bs.ErrInvalid)
		return false
	}
	return true
}
func (s *Server) handleBScoreConfig(w http.ResponseWriter, r *http.Request) {
	if s.bscore == nil {
		writeError(w, 503, errors.New("B leaderboard unavailable"))
		return
	}
	var in bs.Config
	if !readBScoreJSON(w, r, &in) {
		return
	}
	if e := s.bscore.Configure(r.Context(), authentication.Principal(r.Context()), r.PathValue("campaign_id"), in); e != nil {
		bscoreError(w, e)
		return
	}
	w.WriteHeader(204)
}
func (s *Server) handleBScoreCommand(w http.ResponseWriter, r *http.Request) {
	if s.bscore == nil {
		writeError(w, 503, errors.New("B leaderboard unavailable"))
		return
	}
	p := authentication.Principal(r.Context())
	if p.Kind != identity.Service {
		writeSecurityError(w, identity.ErrForbidden)
		return
	}
	if !s.budget.allow("bscore:"+p.SubjectID+":"+p.Bounds.CampaignID, 120, time.Now()) {
		w.Header().Set("Retry-After", "1")
		writeError(w, 429, errors.New("adjustment rate exceeded"))
		return
	}
	// Existing bounded request budget isolates a source without allocating per-alert goroutines.
	var in bs.Command
	if !readBScoreJSON(w, r, &in) {
		return
	}
	out, e := s.bscore.Accept(r.Context(), p, in)
	if e != nil {
		bscoreError(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 202, out)
}
func (s *Server) handleBScoreSnapshot(w http.ResponseWriter, r *http.Request) {
	cid := r.URL.Query().Get("campaign_id")
	if cid == "" {
		writeError(w, http.StatusBadRequest, bs.ErrInvalid)
		return
	}
	s.serveBScoreSnapshot(w, r, cid)
}

func (s *Server) handleContestantBScoreSnapshot(w http.ResponseWriter, r *http.Request) {
	s.serveBScoreSnapshot(w, r, contestantFrom(r.Context()).CampaignID)
}

func (s *Server) serveBScoreSnapshot(w http.ResponseWriter, r *http.Request, cid string) {
	if s.bscore == nil {
		writeError(w, 503, errors.New("B leaderboard unavailable"))
		return
	}
	p := authentication.Principal(r.Context())
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		var e error
		limit, e = strconv.Atoi(raw)
		if e != nil {
			writeError(w, 400, bs.ErrInvalid)
			return
		}
	}
	out, e := s.bscore.Snapshot(r.Context(), p, cid, r.URL.Query().Get("after"), limit)
	if e != nil {
		bscoreError(w, e)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, out)
}

func (s *Server) handleBScoreTargets(w http.ResponseWriter, r *http.Request) {
	if s.bscore == nil {
		writeError(w, 503, errors.New("B leaderboard unavailable"))
		return
	}
	cid := r.PathValue("campaign_id")
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		var err error
		limit, err = strconv.Atoi(raw)
		if err != nil {
			writeError(w, 400, bs.ErrInvalid)
			return
		}
	}
	out, err := s.bscore.TargetContexts(r.Context(), authentication.Principal(r.Context()), cid, r.URL.Query().Get("after"), limit)
	if err != nil {
		bscoreError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, out)
}

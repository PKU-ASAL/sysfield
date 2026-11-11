package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scoring"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"net/http"
	"time"
)

type submitRequest struct {
	Flag string `json:"flag"`
}
type submitResult struct {
	SubmissionID string `json:"submission_id,omitempty"`
	Status       string `json:"status"`
	AwardedScore int    `json:"awarded_score,omitempty"`
	ScoreDelta   int    `json:"score_delta"`
}

func (s *Server) handleContestantSubmit(w http.ResponseWriter, r *http.Request) {
	if s.scoring == nil {
		writeError(w, 503, errors.New("scoring unavailable"))
		return
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(5 * time.Second))
	defer func() { _ = http.NewResponseController(w).SetReadDeadline(time.Time{}) }()
	var req submitRequest
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&req) != nil || req.Flag == "" {
		writeError(w, 400, errors.New("submit requires a flag"))
		return
	}
	p := authentication.Principal(r.Context())
	key := p.CampaignID + ":" + p.TeamID
	if s.admission != nil {
		done, ok := s.admission.acquire(key)
		if !ok {
			w.Header().Set("Retry-After", "1")
			writeError(w, 503, userError("提交繁忙，请退避后重试"))
			return
		}
		defer done()
	}
	ctx, cancel := context.WithTimeout(r.Context(), 7*time.Second)
	defer cancel()
	result, err := s.scoring.Submit(ctx, authentication.Principal(r.Context()), r.PathValue("assignment_id"), req.Flag)
	if result.SubmissionID != "" {
		w.Header().Set("X-Submission-ID", result.SubmissionID)
	}
	if err != nil {
		if releaseError(w, err) {
			return
		}
		switch {
		case errors.Is(err, scoring.ErrClosed):
			writeError(w, 409, err)
		case errors.Is(err, identity.ErrForbidden), errors.Is(err, identity.ErrUnauthenticated):
			writeSecurityError(w, err)
		default:
			writeError(w, 503, errors.New("submission unavailable"))
		}
		return
	}
	writeJSON(w, 200, submitResult{SubmissionID: result.SubmissionID, Status: result.Status, AwardedScore: result.AwardedScore, ScoreDelta: result.ScoreDelta})
}

func (s *Server) handleFlagProgress(w http.ResponseWriter, r *http.Request) {
	if s.scoring == nil {
		writeError(w, 503, errors.New("scoring unavailable"))
		return
	}
	result, err := s.scoring.Progress(r.Context(), authentication.Principal(r.Context()), r.PathValue("assignment_id"))
	if err != nil {
		if errors.Is(err, scoring.ErrNotFound) {
			writeError(w, 404, err)
			return
		}
		writeSecurityError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, result)
}

func (s *Server) handleFlagSubmissions(w http.ResponseWriter, r *http.Request) {
	if s.scoring == nil {
		writeError(w, 503, errors.New("scoring unavailable"))
		return
	}
	result, err := s.scoring.Submissions(r.Context(), authentication.Principal(r.Context()), r.PathValue("assignment_id"), r.URL.Query().Get("cursor"))
	if err != nil {
		switch {
		case errors.Is(err, scoring.ErrInvalidCursor):
			writeError(w, 400, err)
		case errors.Is(err, scoring.ErrNotFound):
			writeError(w, 404, err)
		case errors.Is(err, identity.ErrForbidden), errors.Is(err, identity.ErrUnauthenticated):
			writeSecurityError(w, err)
		default:
			writeError(w, 503, errors.New("submission history unavailable"))
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, result)
}

func (s *Server) handleAdminSubmissions(w http.ResponseWriter, r *http.Request) {
	if s.scoring == nil {
		writeError(w, 503, errors.New("scoring unavailable"))
		return
	}
	result, err := s.scoring.AdminSubmissions(r.Context(), authentication.Principal(r.Context()), r.PathValue("campaign_id"), r.URL.Query().Get("cursor"))
	if err != nil {
		switch {
		case errors.Is(err, scoring.ErrInvalidCursor):
			writeError(w, 400, err)
		case errors.Is(err, identity.ErrForbidden), errors.Is(err, identity.ErrUnauthenticated):
			writeSecurityError(w, err)
		default:
			writeError(w, 503, errors.New("submission history unavailable"))
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, result)
}

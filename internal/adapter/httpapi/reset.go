package httpapi

import (
	"encoding/json"
	"errors"
	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	appreset "github.com/pku-asal/cyberfield/internal/app/reset"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"net/http"
)

func resetError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, identity.ErrUnauthenticated), errors.Is(err, identity.ErrForbidden):
		writeSecurityError(w, err)
	case errors.Is(err, appreset.ErrInvalidRequest):
		writeError(w, 400, err)
	case errors.Is(err, appreset.ErrNotFound):
		writeError(w, 404, err)
	case errors.Is(err, appreset.ErrConflict), errors.Is(err, appreset.ErrPolicy):
		writeError(w, 409, err)
	default:
		writeError(w, 503, errors.New("reset service unavailable"))
	}
}
func (s *Server) handleResetAssignment(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Reason string `json:"reason"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
		writeError(w, 400, appreset.ErrInvalidRequest)
		return
	}
	result, err := s.resetter.Submit(r.Context(), authentication.Principal(r.Context()), r.PathValue("assignment_id"), r.Header.Get("Idempotency-Key"), in.Reason)
	if err != nil {
		resetError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 202, result)
}
func (s *Server) handleGetReset(w http.ResponseWriter, r *http.Request) {
	result, err := s.resetter.GetRequest(r.Context(), authentication.Principal(r.Context()), r.PathValue("request_id"))
	if err != nil {
		resetError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, result)
}
func (s *Server) handleApproveReset(w http.ResponseWriter, r *http.Request) {
	s.decideReset(w, r, true)
}
func (s *Server) handleRejectReset(w http.ResponseWriter, r *http.Request) {
	s.decideReset(w, r, false)
}
func (s *Server) decideReset(w http.ResponseWriter, r *http.Request, approve bool) {
	result, err := s.resetter.DecideRequest(r.Context(), authentication.Principal(r.Context()), r.PathValue("request_id"), approve)
	if err != nil {
		resetError(w, err)
		return
	}
	writeJSON(w, 200, result)
}

func (s *Server) handleListReset(w http.ResponseWriter, r *http.Request) {
	rows, err := s.resetter.ListRequests(r.Context(), authentication.Principal(r.Context()), r.PathValue("assignment_id"))
	if err != nil {
		resetError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"requests": rows})
}

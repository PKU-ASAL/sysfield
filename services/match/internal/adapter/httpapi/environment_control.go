package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	ec "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/environmentcontrol"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

type environmentController interface {
	Control(context.Context, ec.Request, identity.Principal) (ec.Result, error)
}

func (s *Server) handlePauseEnvironment(w http.ResponseWriter, r *http.Request) {
	s.controlEnvironment(w, r, "pause")
}
func (s *Server) handleResumeEnvironment(w http.ResponseWriter, r *http.Request) {
	s.controlEnvironment(w, r, "resume")
}
func (s *Server) handleArchiveEnvironment(w http.ResponseWriter, r *http.Request) {
	s.controlEnvironment(w, r, "archive")
}
func (s *Server) controlEnvironment(w http.ResponseWriter, r *http.Request, op string) {
	w.Header().Set("Cache-Control", "no-store")
	if s.environmentControl == nil {
		writeError(w, 503, errors.New("environment control unavailable"))
		return
	}
	var body struct {
		Reason     string `json:"reason"`
		Generation *int   `json:"expected_generation"`
		Version    *int64 `json:"expected_version"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&body); err != nil || body.Generation == nil || body.Version == nil {
		writeError(w, 400, ec.ErrInvalid)
		return
	}
	if decoder.Decode(new(any)) != io.EOF {
		writeError(w, 400, ec.ErrInvalid)
		return
	}
	in := ec.Request{AssignmentID: r.PathValue("assignment_id"), Key: r.Header.Get("Idempotency-Key"), Operation: op, Reason: body.Reason, Generation: *body.Generation, Version: *body.Version}
	result, err := s.environmentControl.Control(r.Context(), in, authentication.Principal(r.Context()))
	if err != nil && releaseError(w, err) {
		return
	}
	var conflict *ec.Conflict
	switch {
	case err == nil:
		writeJSON(w, 202, result)
	case errors.Is(err, identity.ErrForbidden), errors.Is(err, identity.ErrUnauthenticated):
		writeSecurityError(w, err)
	case errors.Is(err, ec.ErrInvalid):
		writeError(w, 400, err)
	case errors.Is(err, ec.ErrNotFound):
		writeError(w, 404, err)
	case errors.As(err, &conflict):
		writeError(w, 409, conflict)
	default:
		writeError(w, 503, errors.New("environment control unavailable"))
	}
}

package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"net/http"
	"slices"
)

type observationWriter interface {
	RegisterObservation(context.Context, string) error
}

func (s *Server) handleRegisterObservation(w http.ResponseWriter, r *http.Request) {
	p := authentication.Principal(r.Context())
	if p.Kind != identity.Service || p.SubjectID != "observations" || p.TokenID != "internal:observations" || !slices.Contains(p.Scopes, "observations:write") {
		writeSecurityError(w, identity.ErrForbidden)
		return
	}
	if s.observationWriter == nil {
		writeError(w, 503, errors.New("observation writer unavailable"))
		return
	}
	var input struct {
		Topology string `json:"topology"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || input.Topology == "" {
		writeError(w, 400, errors.New("invalid observation reference"))
		return
	}
	err := s.observationWriter.RegisterObservation(r.Context(), input.Topology)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, 404, errors.New("unknown topology"))
		return
	}
	if err != nil {
		writeError(w, 500, errors.New("observation reference unavailable"))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

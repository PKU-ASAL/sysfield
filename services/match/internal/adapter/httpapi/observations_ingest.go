package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/query"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

type observationWriter interface {
	RegisterObservation(context.Context, string) (string, error)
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
	tenant, err := s.observationWriter.RegisterObservation(r.Context(), input.Topology)
	if errors.Is(err, query.ErrNotFound) {
		writeError(w, 404, errors.New("unknown topology"))
		return
	}
	if err != nil {
		writeError(w, 500, errors.New("observation reference unavailable"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"tenant_id": tenant})
}

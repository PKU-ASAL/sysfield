package httpapi

import (
	"errors"
	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"github.com/pku-asal/cyberfield/internal/core/scenario"
	"net/http"
)

func (s *Server) assignmentVisibility(r *http.Request, revision string) (scenario.Visibility, error) {
	if s.scenarios == nil {
		return scenario.Visibility{}, errors.New("scenario reader unavailable")
	}
	rev, _, err := s.scenarios.GetScenario(r.Context(), revision)
	// Deleted revisions have no contestant policy. Administrators retain their
	// existing full history access; every non-admin still fails closed.
	if errors.Is(err, scenario.ErrNotFound) && authentication.Principal(r.Context()).IsAdmin() {
		return scenario.Visibility{Full: true, AdminOnlyObservation: true}, nil
	}
	if err != nil {
		return scenario.Visibility{}, err
	}
	return scenario.ParseVisibility(rev.Metadata)
}

package httpapi

import (
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
	"net/http"
)

func (s *Server) assignmentVisibility(r *http.Request, revision string) (scenario.Visibility, error) {
	if s.scenarios == nil {
		return scenario.Visibility{}, errors.New("scenario reader unavailable")
	}
	rev, _, err := s.scenarios.GetScenario(r.Context(), revision)
	if err != nil {
		return scenario.Visibility{}, err
	}
	return scenario.ParseVisibility(rev.Metadata)
}

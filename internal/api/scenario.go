package api

import (
	"errors"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/core"
)

type publishScenarioRequest struct {
	Provider string `json:"provider"`
	Source   string `json:"source"`
	Content  string `json:"content"`
}

type scenarioRevisionResponse struct {
	ID         string `json:"id"`
	ScenarioID string `json:"scenario_id"`
	Provider   string `json:"provider"`
	Source     string `json:"source"`
	Digest     string `json:"digest"`
}

func (s *server) publishScenario(w http.ResponseWriter, r *http.Request) {
	var request publishScenarioRequest
	if err := decodeJSON(w, r, &request); err != nil {
		decodeError(w, err)
		return
	}
	revision, err := s.application.PublishScenario(r.Context(), r.PathValue("scenario"), request.Provider, request.Source, []byte(request.Content))
	if err != nil {
		if errors.Is(err, core.ErrInvalidScenarioRevision) {
			err = NewRequestValidationError(err.Error(), nil)
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, revisionResponse(revision))
}

func revisionResponse(revision core.ScenarioRevision) scenarioRevisionResponse {
	return scenarioRevisionResponse{ID: revision.ID, ScenarioID: revision.ScenarioID, Provider: revision.Provider, Source: revision.Source, Digest: revision.Digest}
}

type prepareScenarioRequest struct {
	Instances int `json:"instances"`
}

func (s *server) prepareScenario(w http.ResponseWriter, r *http.Request) {
	var request prepareScenarioRequest
	if err := decodeJSON(w, r, &request); err != nil {
		decodeError(w, err)
		return
	}
	if request.Instances < 1 || request.Instances > 1000 {
		writeInvalid(w, "instances must be between 1 and 1000")
		return
	}
	ids, err := s.application.PrepareScenario(r.Context(), r.PathValue("revision"), request.Instances)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string][]string{"sandbox_ids": ids})
}

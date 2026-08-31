package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
)

type publishScenarioRequest struct {
	Provider string `json:"provider"`
	Source   string `json:"source"`
	Content  string `json:"content"`
}

type scenarioRevisionResponse struct {
	ID                  string                    `json:"id"`
	ScenarioID          string                    `json:"scenario_id"`
	Provider            string                    `json:"provider"`
	Source              string                    `json:"source"`
	Digest              string                    `json:"digest"`
	Bundle              *scenario.BundleDescriptor `json:"bundle,omitempty"`
	CompetitionEligible bool                      `json:"competition_eligible"`
	CreatedAt           string                    `json:"created_at,omitempty"`
}

type rawBundlePublisher interface {
	PublishRawScenarioBundle(context.Context, string, []byte) (scenario.ScenarioRevision, error)
}
type rawBundleResolver interface {
	ResolveRawScenarioBundle(context.Context, string, []byte) (scenario.ScenarioResolution, error)
}

func (s *server) resolveScenarioBundle(w http.ResponseWriter, r *http.Request) {
	resolver, ok := s.application.(rawBundleResolver)
	if !ok {
		writeError(w, fmt.Errorf("bundle resolution is not configured"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128<<20)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		decodeError(w, err)
		return
	}
	resolution, err := resolver.ResolveRawScenarioBundle(r.Context(), r.PathValue("scenario"), raw)
	if err != nil {
		writeError(w, NewRequestValidationError(err.Error(), nil))
		return
	}
	response := revisionResponse(resolution.Revision, true)
	writeJSON(w, http.StatusOK, struct {
		scenarioRevisionResponse
		Exists bool `json:"exists"`
	}{response, resolution.Exists})
}

func (s *server) publishScenarioBundle(w http.ResponseWriter, r *http.Request) {
	publisher, ok := s.application.(rawBundlePublisher)
	if !ok {
		writeError(w, fmt.Errorf("bundle publication is not configured"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128<<20)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		decodeError(w, err)
		return
	}
	revision, err := publisher.PublishRawScenarioBundle(r.Context(), r.PathValue("scenario"), raw)
	if err != nil {
		writeError(w, NewRequestValidationError(err.Error(), nil))
		return
	}
	writeJSON(w, http.StatusCreated, revisionResponse(revision, true))
}

func (s *server) publishScenario(w http.ResponseWriter, r *http.Request) {
	var request publishScenarioRequest
	if err := decodeJSON(w, r, &request); err != nil {
		decodeError(w, err)
		return
	}
	revision, err := s.application.PublishScenario(r.Context(), r.PathValue("scenario"), request.Provider, request.Source, []byte(request.Content))
	if err != nil {
		if errors.Is(err, scenario.ErrInvalidScenarioRevision) {
			err = NewRequestValidationError(err.Error(), nil)
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, revisionResponse(revision, false))
}

func (s *server) listScenarios(w http.ResponseWriter, r *http.Request) {
	revisions, err := s.application.ListScenarios(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	response := make([]scenarioRevisionResponse, 0, len(revisions))
	for _, revision := range revisions {
		response = append(response, revisionResponse(revision, false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"scenarios": response})
}

func revisionResponse(revision scenario.ScenarioRevision, competitionEligible bool) scenarioRevisionResponse {
	created := ""
	if !revision.CreatedAt.IsZero() {
		created = revision.CreatedAt.UTC().Format(time.RFC3339)
	}
	return scenarioRevisionResponse{ID: revision.ID, ScenarioID: revision.ScenarioID, Provider: revision.Provider, Source: revision.Source, Digest: revision.Digest, Bundle: revision.Bundle, CompetitionEligible: competitionEligible, CreatedAt: created}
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
	if request.Instances < 1 || request.Instances > 254 {
		writeInvalid(w, "instances must be between 1 and 254")
		return
	}
	ids, err := s.application.PrepareScenario(r.Context(), r.PathValue("revision"), request.Instances)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string][]string{"sandbox_ids": ids})
}

// getRevisionTopology exposes a published revision's topology metadata so the
// console can preview a scenario's shape before committing it to a Challenge.
func (s *server) getRevisionTopology(w http.ResponseWriter, r *http.Request) {
	if s.topology == nil {
		writeError(w, fmt.Errorf("topology metadata is not configured"))
		return
	}
	metadata, err := s.topology.GetRevisionTopologyMetadata(r.Context(), r.PathValue("revision"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, metadata)
}

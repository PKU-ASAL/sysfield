package api

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/core"
)

type publishScenarioRequest struct {
	Provider        string `json:"provider"`
	Source          string `json:"source"`
	Content         string `json:"content"`
	Bundle          string `json:"bundle,omitempty"`
	BundleDigest    string `json:"bundle_digest,omitempty"`
	BundleSize      int64  `json:"bundle_size,omitempty"`
	ManifestVersion int    `json:"manifest_version,omitempty"`
}

type scenarioRevisionResponse struct {
	ID         string                 `json:"id"`
	ScenarioID string                 `json:"scenario_id"`
	Provider   string                 `json:"provider"`
	Source     string                 `json:"source"`
	Digest     string                 `json:"digest"`
	Bundle     *core.BundleDescriptor `json:"bundle,omitempty"`
}

type bundlePublisher interface {
	PublishScenarioBundle(context.Context, string, string, string, []byte, core.BundleDescriptor) (core.ScenarioRevision, error)
}

func (s *server) publishScenario(w http.ResponseWriter, r *http.Request) {
	var request publishScenarioRequest
	if err := decodeJSON(w, r, &request); err != nil {
		decodeError(w, err)
		return
	}
	var revision core.ScenarioRevision
	var err error
	if request.Bundle != "" {
		raw, decodeErr := base64.StdEncoding.DecodeString(request.Bundle)
		if decodeErr != nil {
			writeInvalid(w, "bundle must be base64")
			return
		}
		publisher, ok := s.application.(bundlePublisher)
		if !ok {
			writeError(w, fmt.Errorf("bundle publication is not configured"))
			return
		}
		descriptor := core.BundleDescriptor{Digest: request.BundleDigest, Ref: "sha256:" + request.BundleDigest, Size: request.BundleSize, ManifestVersion: request.ManifestVersion}
		revision, err = publisher.PublishScenarioBundle(r.Context(), r.PathValue("scenario"), request.Provider, request.Source, raw, descriptor)
	} else {
		revision, err = s.application.PublishScenario(r.Context(), r.PathValue("scenario"), request.Provider, request.Source, []byte(request.Content))
	}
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
	return scenarioRevisionResponse{ID: revision.ID, ScenarioID: revision.ScenarioID, Provider: revision.Provider, Source: revision.Source, Digest: revision.Digest, Bundle: revision.Bundle}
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

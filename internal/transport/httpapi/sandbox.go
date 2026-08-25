package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

type sandboxResponse struct {
	ID               string                     `json:"id"`
	RevisionID       string                     `json:"revision_id"`
	Provider         string                     `json:"provider"`
	Generation       int64                      `json:"generation"`
	State            sandbox.SandboxState       `json:"state"`
	Version          int64                      `json:"version"`
	QuarantineReason string                     `json:"quarantine_reason,omitempty"`
	Operation        *providerOperationResponse `json:"operation,omitempty"`
	Initialization   *initializationResponse    `json:"initialization,omitempty"`
}

type initializationResponse struct {
	State           string                           `json:"state"`
	Generation      int64                            `json:"generation"`
	Attempt         int                              `json:"attempt"`
	BundleDigest    string                           `json:"bundle_digest"`
	LastErrorClass  string                           `json:"last_error_class"`
	GeneratedValues []generatedValueMetadataResponse `json:"generated_values"`
}

type generatedValueMetadataResponse struct {
	ID               string                             `json:"id"`
	DefinitionKey    string                             `json:"definition_key"`
	Purpose          string                             `json:"purpose"`
	Digest           string                             `json:"digest"`
	DefinitionDigest string                             `json:"definition_digest,omitempty"`
	State            initialization.GeneratedValueState `json:"state"`
	CreatedAt        time.Time                          `json:"created_at"`
	RetiredAt        *time.Time                         `json:"retired_at,omitempty"`
}

type providerOperationResponse struct {
	ExternalID string                  `json:"external_id"`
	Status     sandbox.OperationStatus `json:"status"`
	Error      string                  `json:"error,omitempty"`
}

func (s *server) listSandboxes(w http.ResponseWriter, r *http.Request) {
	boxes, err := s.sandboxes.ListSandboxes(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	items := make([]sandboxResponse, len(boxes))
	for i := range boxes {
		items[i], err = s.sandboxView(r.Context(), boxes[i])
		if err != nil {
			writeError(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string][]sandboxResponse{"sandboxes": items})
}

func (s *server) getSandbox(w http.ResponseWriter, r *http.Request) {
	box, err := s.sandboxes.GetSandbox(r.Context(), r.PathValue("sandbox"))
	if err != nil {
		writeError(w, err)
		return
	}
	view, err := s.sandboxView(r.Context(), box)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *server) destroySandbox(w http.ResponseWriter, r *http.Request) {
	s.requestDestroy(w, r, false)
}

func (s *server) retryDestroySandbox(w http.ResponseWriter, r *http.Request) {
	s.requestDestroy(w, r, true)
}

func (s *server) requestDestroy(w http.ResponseWriter, r *http.Request, retry bool) {
	if s.destroyer == nil {
		writeError(w, errors.New("destroy capability unavailable"))
		return
	}
	box, err := s.destroyer.RequestDestroy(r.Context(), r.PathValue("sandbox"), retry)
	if err != nil {
		writeError(w, err)
		return
	}
	view, err := s.sandboxView(r.Context(), box)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, view)
}

func (s *server) sandboxView(ctx context.Context, box sandbox.Sandbox) (sandboxResponse, error) {
	view := sandboxResponse{
		ID: box.ID(), RevisionID: box.RevisionID(), Provider: box.Provider(), Generation: box.Generation(),
		State: box.State(), Version: box.Version(), QuarantineReason: box.QuarantineReason(),
	}
	operation := box.ProviderOperation()
	if operation.ExternalID != "" {
		view.Operation = &providerOperationResponse{ExternalID: operation.ExternalID, Status: operation.Status, Error: operation.Error}
	}
	queries, ok := s.sandboxes.(initializationProjectionQueries)
	if !ok {
		return view, nil
	}
	initialization, err := queries.GetInitialization(ctx, box.ID(), box.Generation())
	if errors.Is(err, sandbox.ErrNotFound) {
		return view, nil
	}
	if err != nil {
		return sandboxResponse{}, err
	}
	values, err := queries.ListGeneratedValueMetadata(ctx, box.ID(), box.Generation())
	if err != nil {
		return sandboxResponse{}, err
	}
	generated := make([]generatedValueMetadataResponse, len(values))
	for i, value := range values {
		generated[i] = generatedValueMetadataResponse{ID: value.ID, DefinitionKey: value.DefinitionKey, Purpose: value.Purpose, Digest: value.Digest, DefinitionDigest: value.DefinitionDigest, State: value.State, CreatedAt: value.CreatedAt}
		if !value.RetiredAt.IsZero() {
			retiredAt := value.RetiredAt
			generated[i].RetiredAt = &retiredAt
		}
	}
	view.Initialization = &initializationResponse{State: initialization.State, Generation: initialization.Generation, Attempt: initialization.Attempt, BundleDigest: initialization.BundleDigest, LastErrorClass: initialization.LastErrorClass, GeneratedValues: generated}
	return view, nil
}

package api

import (
	"net/http"

	"github.com/pku-asal/cyberfield/internal/core"
)

type sandboxResponse struct {
	ID               string                     `json:"id"`
	RevisionID       string                     `json:"revision_id"`
	Provider         string                     `json:"provider"`
	Generation       int64                      `json:"generation"`
	State            core.SandboxState          `json:"state"`
	Version          int64                      `json:"version"`
	QuarantineReason string                     `json:"quarantine_reason,omitempty"`
	Operation        *providerOperationResponse `json:"operation,omitempty"`
}

type providerOperationResponse struct {
	ExternalID string               `json:"external_id"`
	Status     core.OperationStatus `json:"status"`
	Error      string               `json:"error,omitempty"`
}

func (s *server) listSandboxes(w http.ResponseWriter, r *http.Request) {
	boxes, err := s.sandboxes.ListSandboxes(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	items := make([]sandboxResponse, len(boxes))
	for i := range boxes {
		items[i] = sandboxView(boxes[i])
	}
	writeJSON(w, http.StatusOK, map[string][]sandboxResponse{"sandboxes": items})
}

func (s *server) getSandbox(w http.ResponseWriter, r *http.Request) {
	box, err := s.sandboxes.GetSandbox(r.Context(), r.PathValue("sandbox"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, sandboxView(box))
}

func sandboxView(box core.Sandbox) sandboxResponse {
	view := sandboxResponse{
		ID: box.ID(), RevisionID: box.RevisionID(), Provider: box.Provider(), Generation: box.Generation(),
		State: box.State(), Version: box.Version(), QuarantineReason: box.QuarantineReason(),
	}
	operation := box.ProviderOperation()
	if operation.ExternalID != "" {
		view.Operation = &providerOperationResponse{ExternalID: operation.ExternalID, Status: operation.Status, Error: operation.Error}
	}
	return view
}

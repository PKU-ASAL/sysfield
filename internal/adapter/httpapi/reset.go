package httpapi

import (
	"errors"
	"github.com/pku-asal/cyberfield/internal/adapter/authentication"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/app/reconcile"
	appreset "github.com/pku-asal/cyberfield/internal/app/reset"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// handleResetAssignment advances one assignment to the next generation,
// leaving the old topology in place for forensics. It maps the use case's
// not-found sentinel to 404, everything else (except success) to 500; success
// returns 202 with the new generation.
func (s *Server) handleResetAssignment(w http.ResponseWriter, r *http.Request) {
	if s.gate != nil {
		s.gate.Lock()
		defer s.gate.Unlock()
	}
	assignmentID := r.PathValue("assignment_id")

	next, err := s.resetter.Reset(r.Context(), authentication.Principal(r.Context()), assignmentID)
	if err != nil {
		if errors.Is(err, campaign.ErrNotFound) {
			writeError(w, http.StatusNotFound, err)
			return
		}
		if errors.Is(err, appreset.ErrConflict) {
			writeError(w, http.StatusConflict, err)
			return
		}
		if errors.Is(err, reconcile.ErrSubnetExhausted) {
			writeError(w, http.StatusInsufficientStorage, err)
			return
		}
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	writeJSON(w, http.StatusAccepted, resetAssignmentResult{
		AssignmentID: assignmentID,
		Generation:   next,
	})
}

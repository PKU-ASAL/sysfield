package httpapi

import (
	"errors"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/app/lifecycle"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// handleArchiveCampaign flips one campaign's state machine to archived. The
// handler does nothing else: the reconciler destroys every topology and
// abandons every unfinished assignment on its next round, per
// campaign.decideArchived. It maps the use case's not-found sentinel to 404
// and its invalid-state sentinel to 409, everything else to 500.
func (s *Server) handleArchiveCampaign(w http.ResponseWriter, r *http.Request) {
	campaignID := r.PathValue("campaign_id")

	state, err := s.archiver.Archive(r.Context(), campaignID)
	if err != nil {
		switch {
		case errors.Is(err, campaign.ErrNotFound):
			writeError(w, http.StatusNotFound, err)
		case errors.Is(err, lifecycle.ErrInvalidState):
			writeError(w, http.StatusConflict, err)
		default:
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}

	writeJSON(w, http.StatusOK, archiveCampaignResult{
		CampaignID: campaignID,
		State:      string(state),
	})
}

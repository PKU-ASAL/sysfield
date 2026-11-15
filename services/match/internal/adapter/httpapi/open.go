package httpapi

import (
	"encoding/json"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scoring"
	"io"
	"net/http"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/lifecycle"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// handleOpenCampaign flips one campaign's state machine to open, so
// grantAccess will hand out credentials. The handler does nothing else. It
// maps the use case's not-found sentinel to 404 and its invalid-state sentinel
// to 409, everything else to 500.
func (s *Server) handleOpenCampaign(w http.ResponseWriter, r *http.Request) {
	campaignID := r.PathValue("campaign_id")

	var req struct {
		ScoringPolicy *scoring.Policy `json:"scoring_policy"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(&req)
	if err != nil && err != io.EOF {
		writeError(w, 400, errors.New("invalid opening policy"))
		return
	}
	if err == nil {
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			writeError(w, 400, errors.New("invalid opening policy"))
			return
		}
	}
	policies := []scoring.Policy{}
	if req.ScoringPolicy != nil {
		policy, e := req.ScoringPolicy.Normalize()
		if e != nil {
			writeError(w, 400, e)
			return
		}
		policies = append(policies, policy)
	}
	state, err := s.opener.Open(r.Context(), campaignID, policies...)
	if err != nil {
		switch {
		case errors.Is(err, campaign.ErrNotFound):
			writeError(w, http.StatusNotFound, err)
		case errors.Is(err, lifecycle.ErrInvalidState), errors.Is(err, lifecycle.ErrConflict):
			writeError(w, http.StatusConflict, err)
		default:
			writeError(w, http.StatusInternalServerError, err)
		}
		return
	}

	writeJSON(w, http.StatusOK, openCampaignResult{
		CampaignID: campaignID,
		State:      string(state),
	})
}

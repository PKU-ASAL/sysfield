package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/adapter/authentication"
	app "git.pku.edu.cn/oslab/sysfield/services/match/internal/app/scenariorelease"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	policy "git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenariorelease"
)

type releaseController interface {
	Change(context.Context, app.Request, identity.Principal) (app.Result, error)
}

func releaseError(w http.ResponseWriter, err error) bool {
	var invalid *policy.Invalid
	var conflict *app.Conflict
	var locked *policy.Locked
	switch {
	case errors.As(err, &invalid):
		writeError(w, 400, err)
	case errors.As(err, &conflict):
		writeJSON(w, 409, map[string]any{"error": conflict.UserMessage(), "blockers": conflict.Blockers})
	case errors.As(err, &locked):
		writeJSON(w, 409, map[string]any{"error": locked.UserMessage(), "code": locked.Decision.Reason, "release": locked.Decision})
	default:
		return false
	}
	return true
}
func (s *Server) handleReleaseRules(w http.ResponseWriter, r *http.Request) {
	s.changeRelease(w, r, true)
}
func (s *Server) handleReleaseMode(w http.ResponseWriter, r *http.Request) {
	s.changeRelease(w, r, false)
}
func (s *Server) changeRelease(w http.ResponseWriter, r *http.Request, rules bool) {
	w.Header().Set("Cache-Control", "no-store")
	if s.scenarioRelease == nil {
		writeError(w, 503, errors.New("release service unavailable"))
		return
	}
	var in app.Request
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil {
		writeError(w, 400, err)
		return
	}
	if d.Decode(new(any)) != io.EOF {
		writeError(w, 400, errors.New("one request required"))
		return
	}
	in.CampaignID = r.PathValue("campaign_id")
	in.Rules = rules
	out, err := s.scenarioRelease.Change(r.Context(), in, authentication.Principal(r.Context()))
	if err != nil {
		if releaseError(w, err) {
			return
		}
		if errors.Is(err, identity.ErrForbidden) || errors.Is(err, identity.ErrUnauthenticated) {
			writeSecurityError(w, err)
			return
		}
		if errors.Is(err, campaign.ErrNotFound) {
			writeError(w, 404, err)
			return
		}
		writeError(w, 500, err)
		return
	}
	writeJSON(w, 202, out)
}
func (s *Server) handleAssignmentScenario(w http.ResponseWriter, r *http.Request) {
	row, err := s.authorizedAssignment(r)
	if err != nil {
		writeSecurityError(w, err)
		return
	}
	r.SetPathValue("revision_id", row.Assignment.ScenarioRevisionID)
	w.Header().Set("Cache-Control", "no-store")
	s.handleGetScenario(w, r)
}

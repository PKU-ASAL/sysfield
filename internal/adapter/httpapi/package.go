package httpapi

import (
	"errors"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
	"github.com/pku-asal/cyberfield/internal/core/access"
)

// handlePackage assembles the contestant package (wg profile + task + contestant
// token) for an arbitrary assignment. It is the operator-facing endpoint — no
// auth — used by the management console.
func (s *Server) handlePackage(w http.ResponseWriter, r *http.Request) {
	result, err := s.assemblePackage(r, r.PathValue("assignment_id"))
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// handleContestantPackage is the contestant-facing package endpoint: the
// assignment must belong to the authenticated team.
func (s *Server) handleContestantPackage(w http.ResponseWriter, r *http.Request) {
	id := contestantFrom(r.Context())
	assignmentID := r.PathValue("assignment_id")

	row, err := s.store.GetAssignment(r.Context(), assignmentID)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if row.Assignment.TeamID != id.TeamID || row.Assignment.CampaignID != id.CampaignID {
		writeError(w, http.StatusForbidden, errors.New("httpapi: assignment does not belong to this team"))
		return
	}
	if !row.Assignment.Active {
		writeError(w, http.StatusConflict, errors.New("httpapi: assignment is suspended; activate it first"))
		return
	}

	result, err := s.assemblePackage(r, assignmentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

// assemblePackage resolves the assignment, calls the CTFd access plugin for the
// full bundle (wg config + captain token + task + challenge mapping), persists
// the captain token and flag→challenge map for submit to read back, and returns
// the package the agent needs (wg config + task + contestant token). The agent
// never sees the captain token or the challenge mapping.
func (s *Server) assemblePackage(r *http.Request, assignmentID string) (packageResult, error) {
	if s.ctfd == nil {
		return packageResult{}, errors.New("httpapi: contestant package not configured (missing CTFd source)")
	}

	row, err := s.store.GetAssignment(r.Context(), assignmentID)
	if errors.Is(err, postgres.ErrNotFound) {
		return packageResult{}, err
	}
	if err != nil {
		return packageResult{}, err
	}
	a := row.Assignment

	challengeID, err := s.ctfd.ChallengeID(r.Context(), a.CampaignID, a.ScenarioRevisionID)
	if err != nil {
		return packageResult{}, err
	}
	// Captain credentials follow scripts/ctfd.py's convention.
	bundle, err := s.ctfd.Access(r.Context(), challengeID, a.CampaignID+"-"+a.TeamID, a.TeamID)
	if err != nil {
		return packageResult{}, err
	}

	challengeMap := make(map[string]int, len(bundle.Challenges))
	for _, c := range bundle.Challenges {
		challengeMap[c.FlagName] = c.ChallengeID
	}
	if err := s.teamTokens.SaveTeamToken(r.Context(), assignmentID, bundle.TeamToken, challengeMap); err != nil {
		return packageResult{}, err
	}

	return packageResult{
		AssignmentID:       assignmentID,
		TeamID:             a.TeamID,
		ScenarioRevisionID: a.ScenarioRevisionID,
		WireGuardConfig:    bundle.WireGuardConfig,
		Task:               bundle.Task,
		ContestantToken:    access.SignContestantToken(s.masterKey, a.CampaignID, a.TeamID),
	}, nil
}

package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/pku-asal/cyberfield/internal/adapter/postgres"
)

// submitRequest is the body of the contestant submit endpoint.
type submitRequest struct {
	Flag string `json:"flag"`
}

// submitResult is the verdict the agent sees: CTFd's scoring status
// ("correct" / "incorrect").
type submitResult struct {
	Status string `json:"status"`
}

// handleContestantSubmit scores one flag for the authenticated team's
// assignment. It verifies the flag's owner via identifyValue and that it
// belongs to this assignment, then scores it through CTFd using the captain
// token the package assembly persisted. The agent holds only the contestant
// token; the captain token never leaves the platform.
func (s *Server) handleContestantSubmit(w http.ResponseWriter, r *http.Request) {
	id := contestantFrom(r.Context())
	assignmentID := r.PathValue("assignment_id")

	row, err := s.assignments.GetAssignment(r.Context(), assignmentID)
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

	var req submitRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Flag == "" {
		writeError(w, http.StatusBadRequest, errors.New("httpapi: submit requires a non-empty flag"))
		return
	}

	// 判定：flag 值自描述，反查出 flag_name 与归属的 assignment。
	verdict, _, err := s.identifyValue(r.Context(), req.Flag)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !verdict.Valid || verdict.AssignmentID == nil || *verdict.AssignmentID != assignmentID || verdict.FlagName == nil {
		writeJSON(w, http.StatusOK, submitResult{Status: "incorrect"})
		return
	}

	// 记分：读平台内部的 captain token + flag→challenge 映射。
	tt, err := s.teamTokens.GetTeamToken(r.Context(), assignmentID)
	if errors.Is(err, postgres.ErrNotFound) {
		writeError(w, http.StatusInternalServerError, errors.New("httpapi: no team token for assignment; assemble the package first"))
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	challengeID, ok := tt.Challenges[*verdict.FlagName]
	if !ok {
		writeJSON(w, http.StatusOK, submitResult{Status: "incorrect"})
		return
	}

	if s.ctfd == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("httpapi: scoring not configured (missing CTFd source)"))
		return
	}
	status, err := s.ctfd.Attempt(r.Context(), tt.Token, challengeID, req.Flag)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, submitResult{Status: status})
}

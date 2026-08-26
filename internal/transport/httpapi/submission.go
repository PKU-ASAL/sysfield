package httpapi

import (
	"context"
	"crypto/sha256"
	"net/http"
	"strings"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
)

type canarySubmissionRequest struct {
	Candidate string `json:"candidate"`
}

// submissionResponse intentionally omits CanaryID. The instance identity is
// an internal ownership reference and exposing it provides no participant
// value while making correlation easier.
type submissionResponse struct {
	ID           string                      `json:"id"`
	AssignmentID string                      `json:"assignment_id"`
	ChallengeID  string                      `json:"challenge_id"`
	State        competition.SubmissionState `json:"state"`
	CreatedAt    string                      `json:"created_at"`
}

func (s *server) submitCanary(w http.ResponseWriter, r *http.Request) {
	team, ok := s.authenticateTeam(w, r)
	if !ok {
		return
	}
	challengeID := r.PathValue("challenge")
	if challengeID == "" {
		writeInvalid(w, "challenge is required")
		return
	}
	key := strings.TrimSpace(r.Header.Get(idempotencyKeyHeader))
	if key == "" || len(key) > 256 {
		writeInvalid(w, idempotencyKeyHeader+" header is required and must be at most 256 bytes")
		return
	}
	var body canarySubmissionRequest
	if err := decodeJSON(w, r, &body); err != nil {
		decodeError(w, err)
		return
	}
	if body.Candidate == "" || len(body.Candidate) > 64<<10 {
		writeInvalid(w, "candidate is required and must be at most 65536 bytes")
		return
	}

	assignments, err := s.competition.ListAssignments(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	var assignment competition.Assignment
	for _, candidate := range assignments {
		if candidate.TeamID == team.ID && candidate.ChallengeID == challengeID {
			assignment = candidate
			break
		}
	}
	if assignment.ID == "" {
		writeError(w, sandbox.ErrNotFound)
		return
	}
	if !s.requireCompetitionRunning(w, r, assignment.ID) {
		return
	}
	ctx := competition.WithAuditMetadata(r.Context(), competition.AuditMetadata{ActorType: "team", ActorID: team.ID, Action: "canary.submit", ResourceType: "assignment", ResourceID: assignment.ID})
	submission, err := s.canarySubmissions.SubmitCanary(ctx, competition.CanarySubmission{AssignmentID: assignment.ID, TeamID: team.ID, ChallengeID: challengeID, Candidate: body.Candidate, IdempotencyKey: key})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, presentSubmission(submission))
}

func presentSubmission(s competition.Submission) submissionResponse {
	return submissionResponse{ID: s.ID, AssignmentID: s.AssignmentID, ChallengeID: s.ChallengeID, State: s.State, CreatedAt: s.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00")}
}

func (s *server) authenticateTeam(w http.ResponseWriter, r *http.Request) (competition.Team, bool) {
	if s.competition == nil {
		writeError(w, context.Canceled)
		return competition.Team{}, false
	}
	token := bearerToken(r)
	hash := sha256.Sum256([]byte(token))
	team, err := s.competition.GetTeamByTokenHash(r.Context(), hash[:])
	if err != nil {
		writeJSON(w, http.StatusForbidden, errorEnvelope{Code: "forbidden", Message: "valid team token required"})
		return competition.Team{}, false
	}
	return team, true
}

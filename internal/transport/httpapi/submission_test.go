package httpapi_test

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/pku-asal/cyberfield/internal/transport/httpapi"
	"github.com/stretchr/testify/require"
)

type submissionStoreStub struct {
	request competition.CanarySubmission
}

func (s *submissionStoreStub) SubmitCanary(_ context.Context, request competition.CanarySubmission) (competition.Submission, error) {
	s.request = request
	return competition.Submission{ID: "submission-a", AssignmentID: request.AssignmentID, TeamID: request.TeamID, ChallengeID: request.ChallengeID, CanaryID: "private-instance-id", State: competition.SubmissionAccepted, CreatedAt: time.Date(2026, 8, 18, 0, 0, 0, 0, time.UTC)}, nil
}

func TestCanarySubmissionParticipantRouteAuthenticatesAndRedactsOwnership(t *testing.T) {
	const token = "team-secret"
	hash := sha256.Sum256([]byte(token))
	now := time.Now().UTC()
	repository := &competitionRepositoryStub{
		team:       competition.Team{ID: "team-a", Name: "Team A", TokenHash: hash[:]},
		assignment: competition.Assignment{ID: "assignment-a", TeamID: "team-a", ChallengeID: "challenge-a", SandboxID: "sandbox-a"},
	}
	repository.competition, _ = competition.NewCompetition("competition-a", "Competition A", now)
	_ = repository.competition.Freeze(now)
	_ = repository.competition.BeginPreparation(true, now)
	_ = repository.competition.MarkReady(4, 4, now)
	_ = repository.competition.Open(now)
	store := &submissionStoreStub{}
	handler := httpapi.NewServer(httpapi.Dependencies{
		Application: applicationStub{publish: func(context.Context, string, string, string, []byte) (scenario.ScenarioRevision, error) {
			return scenario.ScenarioRevision{}, nil
		}, prepare: func(context.Context, string, int) ([]string, error) { return nil, nil }},
		Sandboxes:   queryStub{get: func(context.Context, string) (sandbox.Sandbox, error) { return sandbox.Sandbox{}, sandbox.ErrNotFound }, list: func(context.Context) ([]sandbox.Sandbox, error) { return nil, nil }},
		Competition: repository, CompetitionState: repository, CanarySubmissions: store,
	})
	req := httptest.NewRequest(http.MethodPost, "/v1/me/challenges/challenge-a/submissions", strings.NewReader(`{"candidate":"canary-value"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", "submit-once")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, req)
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.JSONEq(t, `{"id":"submission-a","assignment_id":"assignment-a","challenge_id":"challenge-a","state":"accepted","created_at":"2026-08-18T00:00:00Z"}`, response.Body.String())
	require.NotContains(t, response.Body.String(), "private-instance-id")
	require.Equal(t, "canary-value", store.request.Candidate)
}

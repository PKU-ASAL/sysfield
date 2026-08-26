package postgres

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
)

// SubmitCanary verifies a candidate against the Canary currently owned by an
// active Assignment. The transaction locks the Assignment, so a replacement
// or concurrent submission cannot change the canary selected for verification.
// Only the outcome is persisted; the candidate itself never leaves this
// process.
func (s *Store) SubmitCanary(ctx context.Context, request competition.CanarySubmission) (competition.Submission, error) {
	if request.AssignmentID == "" || request.TeamID == "" || request.ChallengeID == "" || request.Candidate == "" || request.IdempotencyKey == "" {
		return competition.Submission{}, competition.ErrInvalidCanarySubmission
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return competition.Submission{}, err
	}
	defer tx.Rollback(ctx)

	keyHash := sha256.Sum256([]byte(request.IdempotencyKey))
	keyHashString := hex.EncodeToString(keyHash[:])
	var existing competition.Submission
	err = tx.QueryRow(ctx, `
		SELECT id,assignment_id,team_id,challenge_id,canary_id,state,created_at
		FROM submissions WHERE assignment_id=$1 AND idempotency_key=$2`, request.AssignmentID, keyHashString).
		Scan(&existing.ID, &existing.AssignmentID, &existing.TeamID, &existing.ChallengeID, &existing.CanaryID, &existing.State, &existing.CreatedAt)
	if err == nil {
		if existing.TeamID != request.TeamID || existing.ChallengeID != request.ChallengeID {
			return competition.Submission{}, competition.ErrCanaryUnavailable
		}
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return competition.Submission{}, mapError(err)
	}

	var teamID, challengeID, sandboxID, canaryID, canarySandboxID, instanceID, generatedSandboxID, digest string
	var generation, assignmentGeneration, generatedGeneration int64
	var competitionState competition.CompetitionState
	var canaryState initialization.GeneratedValueState
	err = tx.QueryRow(ctx, `
		SELECT a.team_id,a.challenge_id,a.sandbox_id,ca.id,ca.sandbox_id,ca.instance_id,ca.generation,
		       COALESCE(a.sandbox_generation,0),g.sandbox_id,g.generation,
		       g.digest,g.state,c.state
		FROM assignments a
		JOIN competitions c ON c.id=a.competition_id
		JOIN canary_assignments ca ON ca.assignment_id=a.id
		JOIN generated_value_instances g ON g.id=ca.instance_id
		WHERE a.id=$1
		FOR UPDATE OF a`, request.AssignmentID).
		Scan(&teamID, &challengeID, &sandboxID, &canaryID, &canarySandboxID, &instanceID, &generation, &assignmentGeneration, &generatedSandboxID, &generatedGeneration, &digest, &canaryState, &competitionState)
	if errors.Is(err, pgx.ErrNoRows) {
		return competition.Submission{}, competition.ErrCanaryUnavailable
	}
	if err != nil {
		return competition.Submission{}, mapError(err)
	}
	// The Assignment lock above serializes concurrent submissions. Re-read the
	// idempotency record after acquiring it so a concurrent first request is
	// replayed rather than surfacing a unique-constraint error.
	err = tx.QueryRow(ctx, `
		SELECT id,assignment_id,team_id,challenge_id,canary_id,state,created_at
		FROM submissions WHERE assignment_id=$1 AND idempotency_key=$2`, request.AssignmentID, keyHashString).
		Scan(&existing.ID, &existing.AssignmentID, &existing.TeamID, &existing.ChallengeID, &existing.CanaryID, &existing.State, &existing.CreatedAt)
	if err == nil {
		if existing.TeamID != request.TeamID || existing.ChallengeID != request.ChallengeID {
			return competition.Submission{}, competition.ErrCanaryUnavailable
		}
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return competition.Submission{}, mapError(err)
	}
	if teamID != request.TeamID || challengeID != request.ChallengeID || competitionState != competition.CompetitionRunning || canaryState != initialization.GeneratedValueActive && canaryState != initialization.GeneratedValueVerified {
		return competition.Submission{}, competition.ErrCanaryUnavailable
	}
	// Assignment generation and Sandbox identity are checked against the
	// selected Canary row as well as its generated-value instance.
	if assignmentGeneration < 1 || assignmentGeneration != generation || generatedGeneration != generation || sandboxID == "" || canarySandboxID != sandboxID || generatedSandboxID != sandboxID || instanceID == "" {
		return competition.Submission{}, competition.ErrCanaryUnavailable
	}

	state := competition.SubmissionInvalid
	if initialization.VerifyCandidateDigest([]byte(request.Candidate), digest) {
		var accepted bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM submissions WHERE assignment_id=$1 AND state=$2)`, request.AssignmentID, competition.SubmissionAccepted).Scan(&accepted); err != nil {
			return competition.Submission{}, mapError(err)
		}
		if accepted {
			state = competition.SubmissionDuplicate
		} else {
			state = competition.SubmissionAccepted
		}
	}

	now := time.Now().UTC()
	submission := competition.Submission{ID: randomID(), AssignmentID: request.AssignmentID, TeamID: teamID, ChallengeID: challengeID, CanaryID: instanceID, State: state, CreatedAt: now}
	_, err = tx.Exec(ctx, `INSERT INTO submissions(id,assignment_id,team_id,challenge_id,canary_id,state,idempotency_key,created_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, submission.ID, submission.AssignmentID, submission.TeamID, submission.ChallengeID, submission.CanaryID, submission.State, keyHashString, now)
	if err != nil {
		return competition.Submission{}, mapError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return competition.Submission{}, mapError(err)
	}
	return submission, nil
}

var _ competition.SubmissionStore = (*Store)(nil)

package competition

import "time"

type SubmissionState string

const (
	SubmissionAccepted  SubmissionState = "accepted"
	SubmissionInvalid   SubmissionState = "invalid"
	SubmissionDuplicate SubmissionState = "duplicate"
)

type Submission struct {
	ID            string          `json:"id"`
	AssignmentID  string          `json:"assignment_id"`
	TeamID        string          `json:"team_id"`
	ChallengeID   string          `json:"challenge_id"`
	CanaryID      string          `json:"canary_id"`
	State         SubmissionState `json:"state"`
	CreatedAt     time.Time       `json:"created_at"`
	ArchivedAt    *time.Time      `json:"archived_at,omitempty"`
	RetainedUntil *time.Time      `json:"retained_until,omitempty"`
}

// CanarySubmission is the untrusted participant input used to verify an
// assignment-owned canary. Candidate is deliberately not part of Submission
// and must never be persisted or returned by an API.
type CanarySubmission struct {
	AssignmentID   string
	TeamID         string
	ChallengeID    string
	Candidate      string
	IdempotencyKey string
}

package competition

import "time"

type SubmissionState string

const (
	SubmissionAccepted  SubmissionState = "accepted"
	SubmissionInvalid   SubmissionState = "invalid"
	SubmissionDuplicate SubmissionState = "duplicate"
)

type Submission struct {
	ID           string          `json:"id"`
	AssignmentID string          `json:"assignment_id"`
	TeamID       string          `json:"team_id"`
	ChallengeID  string          `json:"challenge_id"`
	CanaryID     string          `json:"canary_id"`
	State        SubmissionState `json:"state"`
	CreatedAt    time.Time       `json:"created_at"`
}

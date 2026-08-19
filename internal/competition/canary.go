package competition

import (
	"errors"
	"time"
)

var ErrCanaryUnavailable = errors.New("canary is unavailable")

var ErrInvalidCanarySubmission = errors.New("invalid canary submission")

type CanaryAssignment struct {
	ID            string     `json:"id"`
	AssignmentID  string     `json:"assignment_id"`
	SandboxID     string     `json:"sandbox_id"`
	Generation    int64      `json:"generation"`
	InstanceID    string     `json:"instance_id"`
	ArchivedAt    *time.Time `json:"archived_at,omitempty"`
	RetainedUntil *time.Time `json:"retained_until,omitempty"`
}

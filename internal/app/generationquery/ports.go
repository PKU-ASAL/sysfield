package generationquery

import (
	"context"
	"time"
)

type Generation struct {
	AssignmentID string     `json:"assignment_id"`
	Generation   int        `json:"generation"`
	StartedAt    time.Time  `json:"started_at"`
	EndedAt      *time.Time `json:"ended_at,omitempty"`
	Topology     string     `json:"topology"`
	Released     bool       `json:"released"`
}
type Reader interface {
	List(context.Context, string) ([]Generation, error)
}

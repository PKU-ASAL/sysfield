package observationarchive

import (
	"context"
	"errors"
	"time"
)

var (
	ErrInvalid    = errors.New("invalid retention input")
	ErrConflict   = errors.New("immutable retention identity conflict")
	ErrStaleClaim = errors.New("stale maintenance claim")
	ErrNoTask     = errors.New("no maintenance task")
)

type PublicationState string

const (
	StateActive           PublicationState = "active"
	StateSealed           PublicationState = "sealed"
	StateCompressed       PublicationState = "compressed"
	StateUploadedVerified PublicationState = "uploaded_verified"
	StateReclaimable      PublicationState = "reclaimable"
	StateReclaimed        PublicationState = "reclaimed"
	StateGap              PublicationState = "gap"
)

type Segment struct {
	Topology     string
	Sequence     uint64
	SourceFile   string
	LogicalBytes int64
	EventCount   int64
	SHA256       string
	State        PublicationState
}
type MaintenanceTask struct {
	ID         int64
	Topology   string
	Sequence   uint64
	Operation  string
	Attempts   int
	LeaseOwner string
	LeaseToken string
	LeaseUntil time.Time
}
type Store interface {
	UpsertSegment(context.Context, Segment) error
	Enqueue(context.Context, string, uint64, string) error
	Claim(context.Context, string, int, string) (MaintenanceTask, error)
	Complete(context.Context, int64, string) error
	Fail(context.Context, int64, string, string) error
	ListSegments(context.Context, string) ([]Segment, error)
}

package scoring

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

var ErrForbidden = identity.ErrForbidden
var ErrNotFound = errors.New("assignment not found")
var ErrClosed = errors.New("scoring: campaign is closed")

type Result struct {
	SubmissionID string
	Status       string
	ScoreDelta   int
	AwardedScore int
}
type Store interface {
	Submissions(context.Context, identity.Principal, string, *SubmissionCursor) (Submissions, error)
	AdminSubmissions(context.Context, identity.Principal, string, *AdminSubmissionCursor) (AdminSubmissions, error)
	Progress(context.Context, identity.Principal, string) (Progress, error)
	Submit(context.Context, []byte, identity.Principal, string, string) (Result, error)
}
type Service struct {
	store Store
	key   []byte
}

func New(store Store, key []byte) *Service { return &Service{store: store, key: key} }
func (s *Service) Submit(ctx context.Context, p identity.Principal, assignmentID, value string) (Result, error) {
	if p.SubjectID == "" {
		return Result{}, identity.ErrUnauthenticated
	}
	if value == "" {
		return Result{Status: "incorrect"}, nil
	}
	return s.store.Submit(ctx, s.key, p, assignmentID, value)
}

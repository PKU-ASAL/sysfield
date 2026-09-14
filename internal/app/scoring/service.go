package scoring

import (
	"context"
	"errors"
)

var ErrForbidden = errors.New("scoring: assignment does not belong to team")
var ErrClosed = errors.New("scoring: campaign is closed")

type Result struct {
	Status       string
	AwardedScore int
}
type Store interface {
	Submit(context.Context, []byte, string, string, string, string) (Result, error)
}
type Service struct {
	store Store
	key   []byte
}

func New(store Store, key []byte) *Service { return &Service{store: store, key: key} }
func (s *Service) Submit(ctx context.Context, campaignID, teamID, assignmentID, value string) (Result, error) {
	if value == "" {
		return Result{Status: "incorrect"}, nil
	}
	return s.store.Submit(ctx, s.key, campaignID, teamID, assignmentID, value)
}

// Package environmentcontrol owns administrator-only assignment controls.
package environmentcontrol

import (
	"context"
	"errors"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
)

var ErrInvalid = errors.New("invalid environment control request")
var ErrNotFound = errors.New("environment not found")

type Conflict struct{ Message string }

func (e *Conflict) Error() string { return e.Message }

type Request struct {
	AssignmentID string    `json:"-"`
	Operation    string    `json:"-"`
	Deadline     time.Time `json:"-"`
	Key          string    `json:"-"`
	Reason       string    `json:"reason"`
	Generation   int       `json:"expected_generation"`
	Version      int64     `json:"expected_version"`
}
type Result struct {
	AssignmentID string `json:"assignment_id"`
	Operation    string `json:"operation"`
	Accepted     bool   `json:"accepted"`
}
type Store interface {
	ControlEnvironment(context.Context, Request, identity.Principal) (Result, error)
}
type Service struct {
	store       Store
	coordinator coordination.Coordinator
	ttl         time.Duration
}

func New(s Store, c coordination.Coordinator, ttl ...time.Duration) *Service {
	d := 30 * time.Minute
	if len(ttl) > 0 && ttl[0] > 0 {
		d = ttl[0]
	}
	return &Service{store: s, coordinator: c, ttl: d}
}
func (s *Service) Control(ctx context.Context, in Request, p identity.Principal) (Result, error) {
	if !p.IsAdmin() || p.Kind != identity.User || p.TokenID != "" {
		return Result{}, identity.ErrForbidden
	}
	if in.AssignmentID == "" || len(in.Key) < 1 || len(in.Key) > 128 || strings.TrimSpace(in.Reason) == "" || len(in.Reason) > 2000 || in.Generation < 0 || in.Version < 1 {
		return Result{}, ErrInvalid
	}
	if in.Operation != "pause" && in.Operation != "resume" && in.Operation != "archive" {
		return Result{}, ErrInvalid
	}
	in.Deadline = time.Now().Add(s.ttl)
	var out Result
	err := s.coordinator.Run(ctx, in.AssignmentID, func(ctx context.Context) error {
		var e error
		out, e = s.store.ControlEnvironment(ctx, in, p)
		return e
	})
	if errors.Is(err, campaign.ErrNotFound) {
		return Result{}, ErrNotFound
	}
	return out, err
}

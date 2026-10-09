// Package reset is the app-layer use case for the "重置" step: advance an
// assignment's generation by one so the reconciler applies a fresh topology
// under a new name. The previous generation is deliberately not destroyed —
// its topology may carry an opponent's attack artifacts, and the contract says
// reset must not reuse the name so forensics can inspect it first.
//
// The use case re-arms the assignment at the next generation; the reconciler
// applies that generation on its next round, exactly like every other state
// change.
package reset

import (
	"context"
	"errors"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/app/authorization"
	"github.com/pku-asal/cyberfield/internal/app/coordination"
	"github.com/pku-asal/cyberfield/internal/core/identity"
	"time"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// AssignmentReader fetches one assignment plus its optimistic version.
type AssignmentReader interface {
	AssignmentForReset(ctx context.Context, assignmentID string) (campaign.Assignment, int64, error)
}

// AssignmentRebuilder advances an assignment to a fresh generation under an
// optimistic version check while preserving the prior topology for forensics.
type AssignmentRebuilder interface {
	CommitReset(ctx context.Context, assignmentID string, expectedVersion int64, nextGeneration int, readyDeadlineAt time.Time) (bool, error)
}

// Clock 让 reset 的新就绪窗口在测试中可控，生产实现直接使用 time.Now。
type Clock interface {
	Now() time.Time
}

// ClockFunc 将普通函数适配为 Clock。
type ClockFunc func() time.Time

func (f ClockFunc) Now() time.Time { return f() }

// ErrConflict reports a concurrent reset or lifecycle transition that won the
// assignment's optimistic version race.
var ErrConflict = errors.New("reset: assignment changed concurrently")

// UseCase is the reset orchestration. It holds no mutable state after
// construction, so a single instance may be shared across goroutines.
type PendingWork interface {
	HasPendingRuntime(context.Context, string) (bool, error)
}
type PendingWorkFunc func(context.Context, string) (bool, error)

func (f PendingWorkFunc) HasPendingRuntime(ctx context.Context, id string) (bool, error) {
	return f(ctx, id)
}

type UseCase struct {
	requestStore  RequestStore
	pending       PendingWork
	coordinator   coordination.Coordinator
	reader        AssignmentReader
	rebuilder     AssignmentRebuilder
	clock         Clock
	readyTimeout  time.Duration
	accessRevoker interface {
		RevokeForReset(context.Context, string) error
	}
}

func (u *UseCase) WithRequestStore(s RequestStore) *UseCase { u.requestStore = s; return u }

// WithAccessRevocation installs the inner peer-revocation barrier. Assembly
// shares the same team scope with access and runtime operations.
func (u *UseCase) WithAccessRevocation(revoker interface {
	RevokeForReset(context.Context, string) error
}) *UseCase {
	u.accessRevoker = revoker
	return u
}

// New builds a UseCase over the given ports.
func New(reader AssignmentReader, rebuilder AssignmentRebuilder, clock Clock, readyTimeout time.Duration) *UseCase {
	return &UseCase{coordinator: coordination.NewKeyed(), reader: reader, rebuilder: rebuilder, clock: clock, readyTimeout: readyTimeout}
}

// Reset advances the assignment to the next generation, returning that
// generation. The old topology is left in place for forensics; the reconciler
// applies the new generation on its next round.
func (u *UseCase) CoordinateWith(c coordination.Coordinator, pending PendingWork) *UseCase {
	u.coordinator = c
	u.pending = pending
	return u
}
func (u *UseCase) ResetWithKey(ctx context.Context, p identity.Principal, assignmentID, key string, reason string) (int, error) {
	if u.requestStore == nil || key == "" {
		return u.Reset(ctx, p, assignmentID)
	}
	a, _, err := u.reader.AssignmentForReset(ctx, assignmentID)
	if err != nil {
		return 0, err
	}
	req, existing, err := u.requestStore.Begin(ctx, assignmentID, key, p, a.Generation)
	if err != nil {
		return 0, err
	}
	if existing {
		if req.Status == "succeeded" && req.NewGeneration != nil {
			return *req.NewGeneration, nil
		}
		return 0, ErrConflict
	}
	next, err := u.Reset(ctx, p, assignmentID)
	_ = u.requestStore.Complete(ctx, req.ID, next, err)
	return next, err
}

func (u *UseCase) Reset(ctx context.Context, p identity.Principal, assignmentID string) (int, error) {
	var result int
	err := u.coordinator.Run(ctx, assignmentID, func(inner context.Context) error {
		var err error
		result, err = u.reset(inner, p, assignmentID)
		return err
	})
	return result, err
}
func (u *UseCase) reset(ctx context.Context, p identity.Principal, assignmentID string) (int, error) {
	if p.SubjectID == "" {
		return 0, identity.ErrUnauthenticated
	}
	a, version, err := u.reader.AssignmentForReset(ctx, assignmentID)
	if err != nil {
		if errors.Is(err, campaign.ErrNotFound) {
			return 0, fmt.Errorf("%w: %s", campaign.ErrNotFound, assignmentID)
		}
		return 0, fmt.Errorf("reset: get assignment %s: %w", assignmentID, err)
	}

	if err := authorization.Check(p, authorization.EnvironmentReset, identity.Bounds{CampaignID: a.CampaignID, TeamID: a.TeamID, AssignmentID: a.ID, Generation: a.Generation}); err != nil {
		return 0, err
	}
	if u.pending == nil {
		return 0, ErrConflict
	}
	pending, err := u.pending.HasPendingRuntime(ctx, assignmentID)
	if err != nil {
		return 0, err
	}
	if pending {
		return 0, ErrConflict
	}
	next := a.Generation + 1
	if u.accessRevoker != nil {
		if err := u.accessRevoker.RevokeForReset(ctx, assignmentID); err != nil {
			return 0, err
		}
	}
	// reset 是一次新的收敛尝试。沿用已经过期的绝对 deadline 会让下一轮
	// Decide 立即写 timeout，因此至少给它一个新的 readyTimeout 窗口。
	readyDeadlineAt := u.clock.Now().Add(u.readyTimeout)
	ok, err := u.rebuilder.CommitReset(ctx, assignmentID, version, next, readyDeadlineAt)
	if err != nil {
		return 0, fmt.Errorf("reset: commit %s: %w", assignmentID, err)
	}
	if !ok {
		return 0, ErrConflict
	}
	return next, nil
}

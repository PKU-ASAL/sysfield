// Package reset is the app-layer use case for the "重置" step: advance an
// assignment's generation by one so the reconciler applies a fresh topology
// under a new name. The previous generation is deliberately not destroyed —
// its topology may carry an opponent's attack artifacts, and the contract says
// reset must not reuse the name so forensics can inspect it first.
//
// The use case only bumps generation; the reconciler does the destroy/apply on
// its next round, exactly like every other state change.
package reset

import (
	"context"
	"errors"
	"fmt"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// AssignmentReader fetches one assignment plus its optimistic version.
type AssignmentReader interface {
	GetAssignment(ctx context.Context, assignmentID string) (campaign.Assignment, int64, error)
}

// AssignmentRebuilder advances an assignment to the next generation under an
// optimistic version check. It is the same CommitRebuild the reconciler uses.
type AssignmentRebuilder interface {
	CommitRebuild(ctx context.Context, assignmentID string, expectedVersion int64, nextGeneration int) (bool, error)
}

// UseCase is the reset orchestration. It holds no mutable state after
// construction, so a single instance may be shared across goroutines.
type UseCase struct {
	reader    AssignmentReader
	rebuilder AssignmentRebuilder
}

// New builds a UseCase over the given ports.
func New(reader AssignmentReader, rebuilder AssignmentRebuilder) *UseCase {
	return &UseCase{reader: reader, rebuilder: rebuilder}
}

// Reset advances the assignment to the next generation, returning that
// generation. The old topology is left in place for forensics; the reconciler
// applies the new generation on its next round.
func (u *UseCase) Reset(ctx context.Context, assignmentID string) (int, error) {
	a, version, err := u.reader.GetAssignment(ctx, assignmentID)
	if err != nil {
		if errors.Is(err, campaign.ErrNotFound) {
			return 0, fmt.Errorf("%w: %s", campaign.ErrNotFound, assignmentID)
		}
		return 0, fmt.Errorf("reset: get assignment %s: %w", assignmentID, err)
	}

	next := a.Generation + 1
	if _, err := u.rebuilder.CommitRebuild(ctx, assignmentID, version, next); err != nil {
		return 0, fmt.Errorf("reset: commit rebuild %s: %w", assignmentID, err)
	}
	return next, nil
}

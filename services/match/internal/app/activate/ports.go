// Package activate coordinates a contestant's active environment switch.
package activate

import (
	"context"
	"errors"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

var ErrUnavailable = errors.New("activation requires an open campaign and a live assignment")
var ErrQuarantined = errors.New("activation is blocked while the previous generation is quarantined")

type AssignmentReader interface {
	GetAssignment(context.Context, string) (campaign.Assignment, error)
}

// Store atomically switches active assignments, persists teardown and lease
// revocation intent, and invalidates the old assignments' packages. It checks
// ownership and the campaign window under database locks before committing.
type Store interface {
	ActivateAssignmentWithDeadline(context.Context, string, string, string, time.Time) ([]string, error)
}
type AccessRevoker interface {
	RevokeAccess(context.Context, string) error
}

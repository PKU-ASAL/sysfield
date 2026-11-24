// Package reset manages durable reset requests. Resource I/O remains in the
// existing access revocation and reconcile journal, never a parallel executor.
package reset

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/coordination"
	"time"
)

var ErrConflict = errors.New("reset: request conflicts with current state")

type Clock interface{ Now() time.Time }
type ClockFunc func() time.Time

func (f ClockFunc) Now() time.Time { return f() }

type UseCase struct {
	requestStore  RequestStore
	coordinator   coordination.Coordinator
	clock         Clock
	readyTimeout  time.Duration
	workers       func(context.Context) []string
	residue       ResidueStore
	workerStatus  func(context.Context, string) (observation string, answering bool)
	accessRevoker interface {
		RevokeForReset(context.Context, string) error
	}
}

func New(store RequestStore, clock Clock, ttl time.Duration) *UseCase {
	return &UseCase{requestStore: store, clock: clock, readyTimeout: ttl}
}
func (u *UseCase) CoordinateWith(c coordination.Coordinator) *UseCase { u.coordinator = c; return u }
func (u *UseCase) WithAccessRevocation(r interface {
	RevokeForReset(context.Context, string) error
}) *UseCase {
	u.accessRevoker = r
	return u
}

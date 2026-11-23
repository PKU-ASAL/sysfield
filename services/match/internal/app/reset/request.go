package reset

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/identity"
	"time"
)

var ErrInvalidRequest = errors.New("重置申请内容不完整")
var ErrPolicy = errors.New("reset: policy does not permit request")
var ErrUnavailable = errors.New("reset: service unavailable")
var ErrNotFound = errors.New("重置申请不存在")

// Placement is an administrator's request about where the next generation goes:
// "require" one worker or "avoid" one. The zero value means no request.
type Placement struct {
	Mode   string `json:"mode"`
	Worker string `json:"worker"`
}

const (
	PlacementRequire = "require"
	PlacementAvoid   = "avoid"
)

func (p Placement) IsZero() bool { return p == Placement{} }

var ErrPlacementForbidden = errors.New("只有管理员可以指定新环境的 worker")
var ErrPlacementInvalid = errors.New("放置要求不正确：mode 必须是 require 或 avoid，worker 必须是已登记的 worker")

type Request struct {
	ID             string     `json:"id"`
	AssignmentID   string     `json:"assignment_id"`
	IdempotencyKey string     `json:"idempotency_key"`
	Status         string     `json:"status"`
	Reason         string     `json:"reason"`
	RequesterSeat  string     `json:"requester_seat,omitempty"`
	ApprovedBy     string     `json:"approved_by,omitempty"`
	OldGeneration  int        `json:"old_generation"`
	NewGeneration  *int       `json:"new_generation,omitempty"`
	Failure        string     `json:"failure,omitempty"`
	AbandonedBy    string     `json:"abandoned_by,omitempty"`
	AbandonReason  string     `json:"abandon_reason,omitempty"`
	AbandonedAt    *time.Time `json:"abandoned_at,omitempty"`
	Placement      *Placement `json:"placement,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	UpdatedAt      time.Time  `json:"updated_at"`
}

// Admission/decision and generation execution are transactional store operations.
// Advance only changes business state; runtime I/O remains in the existing journal.
type RequestStore interface {
	Admit(context.Context, string, string, string, identity.Principal, Placement) (Request, error)
	Decision(context.Context, string, identity.Principal, bool) (Request, error)
	Abandon(context.Context, string, identity.Principal, string) (Request, error)
	Request(context.Context, string, identity.Principal) (Request, error)
	ListRequests(context.Context, string, identity.Principal) ([]Request, error)
	DueRequests(context.Context) ([]Request, error)
	AttemptRequest(context.Context, string) error
	AdvanceRequest(context.Context, string, time.Time) error
}

func (u *UseCase) Submit(ctx context.Context, p identity.Principal, id, key, reason string, place Placement) (Request, error) {
	if u.requestStore == nil {
		return Request{}, ErrUnavailable
	}
	if !place.IsZero() {
		if place.Mode != PlacementRequire && place.Mode != PlacementAvoid {
			return Request{}, ErrPlacementInvalid
		}
		if u.workers == nil {
			return Request{}, ErrPlacementInvalid
		}
		known := false
		for _, name := range u.workers(ctx) {
			known = known || name == place.Worker
		}
		if !known {
			return Request{}, ErrPlacementInvalid
		}
	}
	return u.requestStore.Admit(ctx, id, key, reason, p, place)
}

// WithWorkers supplies the names of the registered workers, so a placement
// request can only name one that exists.
func (u *UseCase) WithWorkers(names func(context.Context) []string) *UseCase {
	u.workers = names
	return u
}
func (u *UseCase) DecideRequest(ctx context.Context, p identity.Principal, id string, approve bool) (Request, error) {
	if u.requestStore == nil {
		return Request{}, ErrUnavailable
	}
	return u.requestStore.Decision(ctx, id, p, approve)
}
func (u *UseCase) AbandonRequest(ctx context.Context, p identity.Principal, id, reason string) (Request, error) {
	if u.requestStore == nil {
		return Request{}, ErrUnavailable
	}
	return u.requestStore.Abandon(ctx, id, p, reason)
}
func (u *UseCase) GetRequest(ctx context.Context, p identity.Principal, id string) (Request, error) {
	if u.requestStore == nil {
		return Request{}, ErrUnavailable
	}
	return u.requestStore.Request(ctx, id, p)
}
func (u *UseCase) RecoverRequests(ctx context.Context) error {
	if u.requestStore == nil || u.coordinator == nil {
		return ErrUnavailable
	}
	requests, err := u.requestStore.DueRequests(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, request := range requests {
		if ctx.Err() != nil {
			return errors.Join(append(failures, ctx.Err())...)
		}
		// Persist rotation before any external I/O, including failed revocation.
		if err := u.requestStore.AttemptRequest(ctx, request.ID); err != nil {
			failures = append(failures, err)
			continue
		}
		step, cancel := context.WithTimeout(ctx, 10*time.Second)
		err = u.coordinator.Run(step, request.AssignmentID, func(inner context.Context) error {
			if request.Status == "running" {
				if u.accessRevoker == nil {
					return ErrUnavailable
				}
				if err := u.accessRevoker.RevokeForReset(inner, request.AssignmentID); err != nil {
					return err
				}
			}
			return u.requestStore.AdvanceRequest(inner, request.ID, u.clock.Now().Add(u.readyTimeout))
		})
		cancel()
		if err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func (u *UseCase) ListRequests(ctx context.Context, p identity.Principal, aid string) ([]Request, error) {
	if u.requestStore == nil {
		return nil, ErrUnavailable
	}
	return u.requestStore.ListRequests(ctx, aid, p)
}

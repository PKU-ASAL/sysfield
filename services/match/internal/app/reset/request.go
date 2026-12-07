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

// ResidueEvidence is what an administrator's acknowledgement rests on: the worker that holds the stranded
// generation and what was observed about it at the time. It is stored with the acknowledgement.
type ResidueEvidence struct {
	Worker string
	Probe  string
}

// ResidueRecord is an acknowledged residue as the administrator's view shows it. Resolved stays empty until the
// worker's own release evidence arrives.
type ResidueRecord struct {
	AcknowledgedBy string     `json:"acknowledged_by"`
	AcknowledgedAt time.Time  `json:"acknowledged_at"`
	Reason         string     `json:"reason"`
	Worker         string     `json:"worker"`
	Observation    string     `json:"observation"`
	ResolvedAt     *time.Time `json:"resolved_at,omitempty"`
}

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

// ResidueStore is the part of the store that acknowledges stranded residue (see AcknowledgeResidue).
type ResidueStore interface {
	ResidueTarget(ctx context.Context, assignmentID string, generation int, p identity.Principal) (worker string, err error)
	AcknowledgeResidue(ctx context.Context, assignmentID string, generation int, p identity.Principal, reason string, evidence ResidueEvidence) error
	// ReleaseStuck says whether the release of the generation has stopped being something retrying can fix (the
	// runtime answered needs_operator again and again, see reconcile.ReleaseNeedsOperator), and why. It only reads.
	ReleaseStuck(ctx context.Context, assignmentID string, generation int) (summary string, stuck bool, err error)
}

// WithResidue supplies the store and a way to observe a worker: what was seen, and whether it is answering as a
// runtime and open to new work. An unregistered worker is not answering.
func (u *UseCase) WithResidue(store ResidueStore, status func(context.Context, string) (observation string, answering bool)) *UseCase {
	u.residue, u.workerStatus = store, status
	return u
}

// AcknowledgeResidue lets an administrator say that generation g of the assignment may still exist on a worker that
// cannot be cleaned up, so the reset waiting on it can move on to a new generation. The worker is observed first.
// A worker that is answering is cleaned up normally and the acknowledgement is refused, with one exception: a
// release the runtime has answered needs_operator to again and again (see reconcile.ReleaseNeedsOperator) will not
// get better by waiting, and the team behind it must not stay blocked. The observation, and for that exception the
// reason the release is stuck, are stored as the evidence. Nothing is marked released.
func (u *UseCase) AcknowledgeResidue(ctx context.Context, p identity.Principal, assignmentID string, generation int, reason string) error {
	if u.residue == nil || u.workerStatus == nil {
		return ErrUnavailable
	}
	worker, err := u.residue.ResidueTarget(ctx, assignmentID, generation, p)
	if err != nil {
		return err
	}
	observation, answering := u.workerStatus(ctx, worker)
	if answering {
		summary, stuck, err := u.residue.ReleaseStuck(ctx, assignmentID, generation)
		if err != nil {
			return err
		}
		if !stuck {
			return ErrWorkerAnswering
		}
		// Both facts matter to whoever reads this later: the worker was healthy, and the release still could not finish.
		observation += "; " + summary
	}
	return u.residue.AcknowledgeResidue(ctx, assignmentID, generation, p, reason, ResidueEvidence{Worker: worker, Probe: observation})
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
	var failures []error
	// A stranded generation is resolved by the worker's own release evidence, never by time or by anyone's say-so.
	if resolver, ok := u.requestStore.(interface {
		ResolveResidues(context.Context) (int, error)
	}); ok {
		if _, err := resolver.ResolveResidues(ctx); err != nil {
			failures = append(failures, err)
		}
	}
	requests, err := u.requestStore.DueRequests(ctx)
	if err != nil {
		return errors.Join(append(failures, err)...)
	}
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

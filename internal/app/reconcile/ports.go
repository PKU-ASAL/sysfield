package reconcile

import (
	"context"
	"errors"
	"time"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

// SubnetIndexCapacity is the number of /24 networks scenario HCL may allocate
// from 10.204.0.0/14. A topology generation holds its slot until archive so a
// retained reset generation can never overlap the replacement.
const SubnetIndexCapacity = 1024

var ErrSubnetExhausted = errors.New("reconcile: subnet allocation capacity exhausted")

// Clock tells the reconciler the current time. campaign.Decide needs Now to
// compare against a deadline; a real clock reads time.Now, a fake in tests
// holds it fixed so a test controls exactly when a deadline has passed.
type Clock interface {
	Now() time.Time
}

// ClockFunc adapts a plain function to Clock, the way http.HandlerFunc adapts
// a function to http.Handler. time.Now itself satisfies this directly:
// ClockFunc(time.Now).
type ClockFunc func() time.Time

func (f ClockFunc) Now() time.Time { return f() }

// AssignmentRecord is one row of what the loop must decide about this round:
// the assignment itself, the state of the campaign it belongs to (Decide
// needs it to recognize an archived campaign), the rebuild budget currently
// in force, and the optimistic version the record was loaded with.
type AssignmentRecord struct {
	Assignment      campaign.Assignment
	CampaignState   campaign.State
	RebuildBudget   int
	Version         int64
	CleanupComplete bool
	CleanupTracked  bool
	SuspendPending  bool
}

// AssignmentStore is the port for the assignment half of the loop's state.
//
// LoadActive re-derives the round's work from storage on every call; nothing
// survives between rounds but what is already committed, so a crashed or
// discarded loop and a freshly built one over the same store pick up
// identically. It must return every assignment whose campaign is open, plus
// archived assignments that still need cleanup — terminal outcomes included, because a
// terminal assignment in an archived campaign still needs to reach
// campaign.Decide once more to trigger cleanup (see decideTerminal in
// internal/core/campaign/decide.go). Filtering by phase or outcome is not
// this port's job: "从状态重新推导，不从队列" means the loop asks the store
// for everything relevant and lets Decide sort out what, if anything, to do.
// Committed campaigns are deliberately excluded: the explicit open transition
// is the resource-allocation boundary.
//
// The Commit* methods use an optimistic version check: a caller passes
// back the version its record was loaded with, and ok is false when another
// writer already committed first. That is decision idempotence in practice —
// two reconciler instances racing on the same assignment is not an error,
// the loser just does nothing further. Each successful commit must persist its
// supplied lifecycle event in the same transaction, including subnet and
// cleanup changes. An event failure rolls everything back; CAS losers emit none.
type AssignmentStore interface {
	LoadCandidate(context.Context, string) (AssignmentRecord, bool, error)
	LoadActive(ctx context.Context) ([]AssignmentRecord, error)

	// CompleteSuspend clears durable teardown intent only after resource and metadata removal.
	CompleteSuspend(ctx context.Context, assignmentID string, expectedVersion int64) (bool, error)

	// ReserveSubnet returns the stable, globally exclusive address-space slot
	// for one topology generation. Repeated calls for the same generation return
	// the original slot; a released generation must never be recreated.
	ReserveSubnet(ctx context.Context, assignmentID string, generation int) (int, error)
	ReadSubnet(ctx context.Context, assignmentID string, generation int) (int, error)

	// CommitReady writes the terminal ready outcome.
	CommitReady(ctx context.Context, assignmentID string, expectedVersion int64, event Event) (ok bool, err error)

	// CommitFailed writes the terminal failed outcome with its class and
	// message.
	CommitFailed(ctx context.Context, assignmentID string, expectedVersion int64, class campaign.FailureClass, message string, event Event) (ok bool, err error)

	// CommitAbandoned writes the archived campaign's abandonment failure and
	// releases allocations for an assignment with no topology to clean up.
	CommitAbandoned(ctx context.Context, assignmentID string, expectedVersion int64, class campaign.FailureClass, message string, event Event) (ok bool, err error)

	// CommitRebuild advances the assignment to nextGeneration and reserves that
	// generation's subnet atomically. Previous generations keep their slots for
	// forensics until archive removes every generation.
	CommitRebuild(ctx context.Context, assignmentID string, expectedVersion int64, nextGeneration int, event Event) (ok bool, err error)

	// CommitDestroyed writes the terminal destroyed outcome over ready/failed
	// once an archived campaign's topology has been released. It is the one
	// terminal write that may overwrite another terminal outcome — archiving
	// outranks convergence — so it guards only on the version CAS, not on
	// outcome IS NULL. A successful commit also releases every subnet allocation
	// after the caller has destroyed and deleted all generations.
	CommitDestroyed(ctx context.Context, assignmentID string, expectedVersion int64, event Event) (ok bool, err error)
}

// TopologyObserver reads the observed half of Decide's input. It corresponds
// to sysbox's GET /v1/topologies/{name} and GET /v1/topologies?prefix=,
// described in api/sysbox.v1.yaml.
type TopologyObserver interface {
	// Observe returns the topology's current status, or nil if no topology
	// with this name exists — precisely the shape
	// campaign.DecisionInput.Observed expects (nil, not a zero value, means
	// "does not exist").
	Observe(ctx context.Context, topologyName string) (*campaign.TopologyStatus, error)

	// ListManaged returns every topology name carrying prefix, for orphan
	// detection via campaign.OrphanTopologies.
	ListManaged(ctx context.Context, prefix string) ([]string, error)
}

// TopologyActuator performs the two side effects Decide can request.
//
// Apply is an upsert, matching sysbox's POST /v1/topologies/{name}/apply
// semantics: it creates the topology on the first call for a generation and
// converges it on every later call, so the caller never branches on whether
// it already exists. That, plus the deterministic name from
// campaign.DeriveTopologyName, is what makes create idempotent without any
// "does it exist yet" check.
//
// inputs carries sensitive values (canary digests and the like) destined for
// sysbox's sensitive input channel. Producing real values is not this task's
// concern — a canary port belongs to a later task — so the executor in this
// package passes an empty map. The parameter stays part of the signature so
// a real sysbox client can satisfy this interface without translation
// gymnastics once that wiring exists.
type TopologyActuator interface {
	Apply(ctx context.Context, topologyName string, revision string, inputs map[string]string) error
	Destroy(ctx context.Context, topologyName string) error
	// Delete removes a topology's metadata/workspace after its resources have
	// been released by Destroy. It is used only on the archive path: destroy
	// alone leaves sysbox's workspace records behind (has_hcl/has_state stay
	// true), so a fully-archived assignment must delete them too. Rebuild and
	// reset deliberately do not delete their superseded generation's metadata
	// — those are kept for forensics.
	Delete(ctx context.Context, topologyName string) error
}

// ArchiveReleaser may provide an idempotent cleanup operation for runtimes
// whose workspace metadata is already incomplete. Older test and adapter
// implementations fall back to Destroy followed by Delete.
type ArchiveReleaser interface {
	Release(ctx context.Context, topologyName string) error
}

// AccessReleaser revokes the assignment's platform access and deletes its
// generated package. It is optional so the reconcile package remains usable
// with lightweight test stores.
type AccessReleaser interface {
	RevokeAccess(ctx context.Context, assignmentID string) error
}

// EventAppender records the append-only history described in
// docs/architecture.md 第三节's 事件账. Append never updates a row; every
// call adds a new one.
type EventAppender interface {
	Append(ctx context.Context, event Event) error
}

// RoundReport summarizes one call to Loop.RunRound: how many assignments were
// considered, and which managed topologies had no expected assignment
// claiming them. Orphans are reported, never destroyed — an orphan may be a
// superseded generation kept for forensics, or a human debugging by hand.
type RoundReport struct {
	Considered int
	Failed     int
	TimedOut   int
	Elapsed    time.Duration
	Orphans    []string
}

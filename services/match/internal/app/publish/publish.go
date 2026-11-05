// Package publish turns a scenario bundle into an immutable published
// revision. It is the app-layer use case for C0
// (docs/design/scenario-authoring.md): validate the bundle's shape, publish
// its sysbox/ subtree to sysbox, compute the content-addressed digest, and
// store the revision. It knows what to do ("publish a bundle") and declares
// the ports it needs; it never knows how a store, a topology publisher, or a
// clock actually works — those live behind adapters.
package publish

import (
	"context"
	"strings"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/scenario"
)

// Clock tells the use case the current time, so published_at is controllable
// in tests exactly the way reconcile.Clock is.
type Clock interface {
	Now() time.Time
}

// ClockFunc adapts a plain function to Clock. time.Now itself satisfies this
// directly: ClockFunc(time.Now).
type ClockFunc func() time.Time

func (f ClockFunc) Now() time.Time { return f() }

// ScenarioStore is the port for scenario persistence. SaveScenario must be
// idempotent — a second save of the same revision_id is not an error — so
// re-publishing an identical bundle succeeds quietly rather than failing on a
// duplicate key.
type ScenarioStore interface {
	SaveScenario(ctx context.Context, rev scenario.Revision, flags []campaign.FlagSpec) error
	GetScenario(ctx context.Context, revisionID string) (scenario.Revision, []campaign.FlagSpec, error)
}

// TopologyPublisher uploads a sysbox project directory tree and returns its
// content-addressed revision digest. It corresponds to sysbox's
// POST /v1/revisions, described in api/sysbox.v1.yaml.
type TopologyPublisher interface {
	Publish(ctx context.Context, files map[string][]byte) (string, error)
}

// UseCase is the publish orchestration. It holds no mutable state after
// construction, so a single instance may be shared across goroutines.
type UseCase struct {
	store     ScenarioStore
	publisher TopologyPublisher
	clock     Clock
}

// New builds a UseCase over the given ports.
func New(store ScenarioStore, publisher TopologyPublisher, clock Clock) *UseCase {
	return &UseCase{store: store, publisher: publisher, clock: clock}
}

// Publish validates a bundle, publishes its sysbox/ subtree to sysbox,
// computes the full-bundle digest, and stores the resulting revision.
// revision_id equals the digest (content addressing), so publishing the same
// bundle twice is idempotent in spirit: the digest is identical, the store
// tolerates the already-existing row, and a repeated publish is not an error.
func (u *UseCase) Publish(ctx context.Context, files scenario.BundleFiles, metadata map[string]string, flags []campaign.FlagSpec) (scenario.Revision, error) {
	if err := scenario.ValidateShape(files); err != nil {
		return scenario.Revision{}, err
	}
	if _, err := scenario.ParseVisibility(metadata); err != nil {
		return scenario.Revision{}, err
	}
	// A topology with no check block can never satisfy Asserted, so Ready stays
	// Unknown and every assignment times out. Reject it at publish instead of
	// letting authors discover it at runtime.
	if err := scenario.RequireChecks(files); err != nil {
		return scenario.Revision{}, err
	}

	subtree := sysboxSubtree(files)
	if len(subtree) == 0 {
		// ValidateShape has already rejected a bundle with no sysbox/ file,
		// so this is defense in depth, not a second source of truth.
		return scenario.Revision{}, &scenario.ShapeError{Missing: []string{scenario.SysboxDirectoryPrefix}}
	}

	sysboxRevision, err := u.publisher.Publish(ctx, subtree)
	if err != nil {
		return scenario.Revision{}, err
	}

	digest := scenario.ComputeDigest(files)
	rev, err := scenario.NewRevision(digest, sysboxRevision, files, metadata, u.clock.Now())
	if err != nil {
		return scenario.Revision{}, err
	}

	if err := u.store.SaveScenario(ctx, rev, flags); err != nil {
		return scenario.Revision{}, err
	}
	return rev, nil
}

// sysboxSubtree extracts the standard sysbox project from a bundle: every
// path under scenario.SysboxDirectoryPrefix, re-rooted to project-relative
// paths (the "sysbox/" prefix stripped). sysbox only ever sees this subtree;
// the competition-side metadata files stay out of it.
func sysboxSubtree(files scenario.BundleFiles) map[string][]byte {
	out := make(map[string][]byte)
	for path, content := range files {
		if strings.HasPrefix(path, scenario.SysboxDirectoryPrefix) {
			out[strings.TrimPrefix(path, scenario.SysboxDirectoryPrefix)] = content
		}
	}
	return out
}

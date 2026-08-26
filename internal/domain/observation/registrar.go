package observation

import (
	"context"
	"errors"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
)

// SandboxReader resolves the sandbox backing an assignment.
type SandboxReader interface {
	GetSandbox(context.Context, string) (sandbox.Sandbox, error)
}

// ManifestReader resolves a scenario revision's observation manifest.
type ManifestReader interface {
	GetRevisionObservationManifest(context.Context, string) ([]byte, error)
}

// AssignmentCompetitionReader resolves the competition that owns an assignment.
type AssignmentCompetitionReader interface {
	GetCompetitionForAssignment(context.Context, string) (competition.Competition, error)
}

// Registrar populates an assignment's observation sources from its scenario
// manifest. It implements competition.ObservationRegistrar and is the single
// place assignment observation registration happens, regardless of how the
// assignment was created.
type Registrar struct {
	Sandboxes    SandboxReader
	Manifests    ManifestReader
	Competitions AssignmentCompetitionReader
	Store        Repository
	Health       HealthProbe
	ExternalRefs map[SourceType]string
}

func (r *Registrar) RegisterAssignmentSources(ctx context.Context, assignment competition.Assignment) error {
	if r == nil || r.Sandboxes == nil || r.Manifests == nil || r.Competitions == nil || r.Store == nil {
		return nil
	}
	box, err := r.Sandboxes.GetSandbox(ctx, assignment.SandboxID)
	if err != nil {
		return err
	}
	raw, err := r.Manifests.GetRevisionObservationManifest(ctx, box.RevisionID())
	if errors.Is(err, scenario.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	manifest, err := ParseManifest(raw)
	if err != nil {
		return err
	}
	c, err := r.Competitions.GetCompetitionForAssignment(ctx, assignment.ID)
	if err != nil {
		return err
	}
	generation := assignment.SandboxGeneration
	if generation < 1 {
		generation = box.Generation()
	}
	_, err = (&Service{Store: r.Store, Health: r.Health, ExternalRefTemplates: r.ExternalRefs}).RegisterSandboxSources(ctx, SandboxBinding{
		CompetitionID: c.ID,
		TeamID:        assignment.TeamID,
		ChallengeID:   assignment.ChallengeID,
		AssignmentID:  assignment.ID,
		SandboxID:     assignment.SandboxID,
		Generation:    generation,
		Manifest:      manifest,
		StartedAt:     assignment.CreatedAt,
		UpdatedAt:     time.Now().UTC(),
	})
	return err
}

var _ competition.ObservationRegistrar = (*Registrar)(nil)

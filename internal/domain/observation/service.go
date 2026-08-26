package observation

import (
	"context"
	"strings"
)

type Repository interface {
	UpsertObservationSource(context.Context, Source) error
	GetObservationSource(context.Context, string) (Source, error)
	ListObservationSources(context.Context, string) ([]Source, error)
}

type HealthProbe interface {
	ObservationHealth(context.Context, SourceType) (Status, string, error)
}

type Service struct {
	Store                Repository
	Health               HealthProbe
	ExternalRefTemplates map[SourceType]string
}

type BundleValidator struct{}

func (BundleValidator) ValidateObservationManifest(manifest []byte, nodes []string) error {
	parsed, err := ParseManifest(manifest)
	if err != nil {
		return err
	}
	declared := map[string]bool{}
	for _, node := range nodes {
		declared[node] = true
	}
	for _, source := range parsed.Sources {
		if source.Scope == SourceScopeNode && !declared[source.Node] {
			return ErrInvalidSource
		}
	}
	return nil
}

func (s *Service) Register(ctx context.Context, source Source) (Source, error) {
	if s == nil || s.Store == nil {
		return Source{}, ErrInvalidSource
	}
	if err := source.Validate(); err != nil {
		return Source{}, err
	}
	if err := s.Store.UpsertObservationSource(ctx, source); err != nil {
		return Source{}, err
	}
	return source, nil
}

func (s *Service) RegisterSandboxSources(ctx context.Context, binding SandboxBinding) ([]Source, error) {
	if s == nil || s.Store == nil {
		return nil, ErrInvalidSource
	}
	if err := binding.Manifest.Validate(); err != nil {
		return nil, err
	}
	if binding.CompetitionID == "" || binding.AssignmentID == "" || binding.SandboxID == "" || binding.Generation < 1 || binding.UpdatedAt.IsZero() {
		return nil, ErrInvalidSource
	}
	startedAt := binding.StartedAt.UTC()
	updatedAt := binding.UpdatedAt.UTC()
	if startedAt.IsZero() {
		startedAt = updatedAt
	}
	sources := make([]Source, 0, len(binding.Manifest.Sources))
	for _, declaration := range binding.Manifest.Sources {
		template := declaration.ExternalRefTemplate
		if override := s.ExternalRefTemplates[declaration.Type]; override != "" {
			template = override
		}
		source := Source{
			ID:            "observation:" + binding.AssignmentID + ":" + declaration.ID,
			CompetitionID: binding.CompetitionID,
			TeamID:        binding.TeamID,
			ChallengeID:   binding.ChallengeID,
			AssignmentID:  binding.AssignmentID,
			SandboxID:     binding.SandboxID,
			Generation:    binding.Generation,
			NodeID:        declaration.Node,
			Type:          declaration.Type,
			Status:        StatusReady,
			CorrelationID: strings.Join([]string{binding.AssignmentID, declaration.ID, binding.SandboxID}, ":"),
			ExternalRef:   renderExternalRef(template, binding, declaration),
			WindowStart:   startedAt,
			UpdatedAt:     updatedAt,
		}
		if s.Health != nil {
			status, failureClass, err := s.Health.ObservationHealth(ctx, declaration.Type)
			if err != nil {
				return nil, err
			}
			source.Status = status
			source.FailureClass = failureClass
			if status != StatusReady {
				source.ExternalRef = ""
			}
		}
		if err := source.Validate(); err != nil {
			return nil, err
		}
		if err := s.Store.UpsertObservationSource(ctx, source); err != nil {
			return nil, err
		}
		sources = append(sources, source)
	}
	return sources, nil
}

func (s *Service) RegisterRollout(ctx context.Context, bundle RolloutBundle) ([]Source, error) {
	if s == nil || s.Store == nil {
		return nil, ErrInvalidSource
	}
	if err := bundle.Validate(); err != nil {
		return nil, err
	}
	sources := bundle.Sources()
	for _, source := range sources {
		if err := source.Validate(); err != nil {
			return nil, err
		}
		if err := s.Store.UpsertObservationSource(ctx, source); err != nil {
			return nil, err
		}
	}
	return sources, nil
}

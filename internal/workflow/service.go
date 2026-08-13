package workflow

import (
	"context"
	"errors"
	"fmt"

	"github.com/pku-asal/cyberfield/internal/core"
)

type Service struct {
	scenarios core.ScenarioRepository
	sandboxes interface {
		core.SandboxRepository
		core.SandboxPreparationStore
	}
}

func NewService(scenarios core.ScenarioRepository, sandboxes interface {
	core.SandboxRepository
	core.SandboxPreparationStore
}) *Service {
	return &Service{scenarios: scenarios, sandboxes: sandboxes}
}

func (s *Service) PublishScenario(ctx context.Context, scenarioID, provider, source string, content []byte) (core.ScenarioRevision, error) {
	revision, err := core.NewScenarioRevision(scenarioID, provider, source, content)
	if err != nil {
		return core.ScenarioRevision{}, err
	}
	existing, err := s.scenarios.FindRevisionByDigest(ctx, scenarioID, revision.Digest)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, core.ErrNotFound) {
		return core.ScenarioRevision{}, err
	}
	if err := s.scenarios.SaveRevision(ctx, revision); err != nil {
		if errors.Is(err, core.ErrAlreadyExists) {
			return s.scenarios.FindRevisionByDigest(ctx, scenarioID, revision.Digest)
		}
		return core.ScenarioRevision{}, err
	}
	return revision, nil
}

func (s *Service) PrepareScenario(ctx context.Context, revisionID string, count int) ([]string, error) {
	if count < 1 || count > 254 {
		return nil, fmt.Errorf("instance count must be between 1 and 254")
	}
	revision, err := s.scenarios.GetRevision(ctx, revisionID)
	if err != nil {
		return nil, err
	}
	if err := ValidateInstanceTemplate(revision); err != nil {
		return nil, err
	}
	ids := make([]string, count)
	boxes := make([]core.Sandbox, count)
	allExist := true
	for i := range count {
		ids[i] = fmt.Sprintf("%s-%03d", revision.ID, i+1)
		box, getErr := s.sandboxes.GetSandbox(ctx, ids[i])
		if getErr == nil {
			if box.RevisionID() != revision.ID || box.Provider() != revision.Provider {
				return nil, core.ErrConflict
			}
			continue
		}
		if !errors.Is(getErr, core.ErrNotFound) {
			return nil, getErr
		}
		allExist = false
		boxes[i], err = core.NewSandboxForRevision(ids[i], revision)
		if err != nil {
			return nil, err
		}
	}
	if allExist {
		return ids, nil
	}
	// A partial pre-existing set is inconsistent with atomic preparation.
	for i := range boxes {
		if boxes[i].ID() == "" {
			return nil, core.ErrConflict
		}
	}
	if err := s.sandboxes.PrepareSandboxes(ctx, boxes); err != nil {
		if errors.Is(err, core.ErrAlreadyExists) {
			for _, id := range ids {
				if _, getErr := s.sandboxes.GetSandbox(ctx, id); getErr != nil {
					return nil, err
				}
			}
			return ids, nil
		}
		return nil, err
	}
	return ids, nil
}

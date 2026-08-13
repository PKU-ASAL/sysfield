package workflow

import (
	"context"
	"errors"
	"fmt"
	"time"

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
	for i := range count {
		ids[i] = fmt.Sprintf("%s-%03d", revision.ID, i+1)
	}
	for attempt := 0; attempt < 8; attempt++ {
		boxes := make([]core.Sandbox, count)
		allExist := true
		partial := false
		for i := range count {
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
		for i := range boxes {
			if boxes[i].ID() == "" {
				partial = true
			}
		}
		if allExist {
			return ids, nil
		}
		if partial {
			if err := waitPrepareRetry(ctx, attempt); err != nil {
				return nil, err
			}
			continue
		}
		if err := s.sandboxes.PrepareSandboxes(ctx, boxes); err != nil {
			if errors.Is(err, core.ErrAlreadyExists) {
				if err := waitPrepareRetry(ctx, attempt); err != nil {
					return nil, err
				}
				continue
			}
			return nil, err
		}
		return ids, nil
	}
	return nil, core.ErrConflict
}

func waitPrepareRetry(ctx context.Context, attempt int) error {
	timer := time.NewTimer(time.Duration(attempt+1) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

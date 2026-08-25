package sandbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
)

type preparationStore interface {
	SandboxRepository
	SandboxPreparationStore
}

type Service struct {
	revisions scenario.ScenarioRepository
	store     preparationStore
}

func NewService(revisions scenario.ScenarioRepository, store preparationStore) *Service {
	return &Service{revisions: revisions, store: store}
}

func (s *Service) PrepareScenario(ctx context.Context, revisionID string, count int) ([]string, error) {
	if count < 1 || count > 254 {
		return nil, fmt.Errorf("instance count must be between 1 and 254")
	}
	revision, err := s.revisions.GetRevision(ctx, revisionID)
	if err != nil {
		return nil, err
	}
	if err := scenario.ValidateInstanceTemplate(revision); err != nil {
		return nil, err
	}
	ids := make([]string, count)
	for i := range count {
		ids[i] = fmt.Sprintf("%s-%03d", revision.ID, i+1)
	}
	for attempt := 0; attempt < 8; attempt++ {
		boxes := make([]Sandbox, count)
		allExist := true
		partial := false
		for i := range count {
			box, getErr := s.store.GetSandbox(ctx, ids[i])
			if getErr == nil {
				if box.RevisionID() != revision.ID || box.Provider() != revision.Provider {
					return nil, ErrConflict
				}
				continue
			}
			if !errors.Is(getErr, ErrNotFound) {
				return nil, getErr
			}
			allExist = false
			boxes[i], err = NewSandboxForRevision(ids[i], revision)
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
		if err := s.store.PrepareSandboxes(ctx, boxes); err != nil {
			if errors.Is(err, ErrAlreadyExists) {
				if err := waitPrepareRetry(ctx, attempt); err != nil {
					return nil, err
				}
				continue
			}
			return nil, err
		}
		return ids, nil
	}
	return nil, ErrConflict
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

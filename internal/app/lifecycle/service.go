// Package lifecycle owns all manual and scheduled campaign transitions.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"github.com/pku-asal/cyberfield/internal/app/coordination"
	"github.com/pku-asal/cyberfield/internal/core/campaign"
	"sync"
	"time"
)

var ErrInvalidState = errors.New("campaign lifecycle: invalid state")
var ErrConflict = errors.New("campaign lifecycle: concurrent change; retry")

type Repository interface {
	GetCampaign(context.Context, string) (campaign.Campaign, int64, error)
	UpdateCampaignState(context.Context, string, campaign.State, int64) (bool, error)
	OpenCampaign(context.Context, string, int64, time.Time) (bool, error)
	FindExpiredCampaigns(context.Context, time.Time) ([]string, error)
}
type Service struct {
	gate      sync.Locker
	resources coordination.ResourceCoordinator
	repo      Repository
	now       func() time.Time
	readyTTL  time.Duration
}

func New(repo Repository, now func() time.Time, readyTTL time.Duration) *Service {
	return &Service{repo: repo, now: now, readyTTL: readyTTL}
}
func (s *Service) Open(ctx context.Context, id string) (campaign.State, error) {
	return s.transition(ctx, id, false, false)
}
func (s *Service) Archive(ctx context.Context, id string) (campaign.State, error) {
	return s.transition(ctx, id, true, false)
}
func (s *Service) Expire(ctx context.Context) ([]string, error) {
	ids, err := s.repo.FindExpiredCampaigns(ctx, s.now())
	if err != nil {
		return nil, err
	}
	var done []string
	var errs []error
	for _, id := range ids {
		state, err := s.transition(ctx, id, true, true)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
		} else if state == campaign.StateArchived {
			done = append(done, id)
		}
	}
	return done, errors.Join(errs...)
}
func (s *Service) transition(ctx context.Context, id string, archive, expiredOnly bool) (campaign.State, error) {
	if s.resources != nil {
		var result campaign.State
		err := s.resources.RunCampaign(ctx, id, func(inner context.Context) error {
			var err error
			result, err = s.transitionWithinScope(inner, id, archive, expiredOnly)
			return err
		})
		return result, err
	}
	if s.gate != nil {
		s.gate.Lock()
		defer s.gate.Unlock()
	}
	return s.transitionWithinScope(ctx, id, archive, expiredOnly)
}
func (s *Service) transitionWithinScope(ctx context.Context, id string, archive, expiredOnly bool) (campaign.State, error) {
	for attempt := 0; attempt < 3; attempt++ {
		c, version, err := s.repo.GetCampaign(ctx, id)
		if err != nil {
			return "", err
		}
		if expiredOnly && c.WindowCloseAt.After(s.now()) {
			return c.State, nil
		}
		target := campaign.StateOpen
		if archive {
			target = campaign.StateArchived
		}
		if c.State == target {
			return target, nil
		}
		if !archive && !c.WindowCloseAt.IsZero() && !s.now().Before(c.WindowCloseAt) {
			return "", fmt.Errorf("%w: campaign has ended", ErrInvalidState)
		}
		if archive && c.State == campaign.StateOpen {
			if err = c.TransitionTo(campaign.StateClosed); err != nil {
				return "", err
			}
		}
		if err = c.TransitionTo(target); err != nil {
			return "", fmt.Errorf("%w: %v", ErrInvalidState, err)
		}
		var ok bool
		if target == campaign.StateOpen {
			deadline := s.now().Add(s.readyTTL)
			if deadline.After(c.WindowCloseAt) {
				deadline = c.WindowCloseAt
			}
			ok, err = s.repo.OpenCampaign(ctx, id, version, deadline)
		} else {
			ok, err = s.repo.UpdateCampaignState(ctx, id, target, version)
		}
		if err != nil {
			return "", err
		}
		if ok {
			return target, nil
		}
	}
	return "", ErrConflict
}

func (s *Service) Coordinate(gate sync.Locker) *Service { s.gate = gate; return s }

func (s *Service) CoordinateResources(c coordination.ResourceCoordinator) *Service {
	s.resources = c
	s.gate = nil
	return s
}

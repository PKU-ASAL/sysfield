package activate

import (
	"context"
	"github.com/pku-asal/cyberfield/internal/app/coordination"
	"log"
	"sync"
	"time"

	"github.com/pku-asal/cyberfield/internal/core/identity"
)

type Service struct {
	assignments AssignmentReader
	store       Store
	access      AccessRevoker
	now         func() time.Time
	ttl         time.Duration
	gate        sync.Locker
	coordinator coordination.Coordinator
}

func New(assignments AssignmentReader, store Store, access AccessRevoker, now func() time.Time, ttl time.Duration) *Service {
	if ttl <= 0 {
		ttl = 30 * time.Minute
	}
	return &Service{assignments: assignments, store: store, access: access, now: now, ttl: ttl}
}

// Coordinate shares the single-controller gate with reconcile and provisioning.
func (s *Service) Coordinate(gate sync.Locker) *Service { s.gate = gate; return s }
func (s *Service) CoordinateWith(c coordination.Coordinator) *Service {
	s.coordinator = c
	s.gate = nil
	return s
}
func (s *Service) Activate(ctx context.Context, p identity.Principal, id string) error {
	if p.SubjectID == "" {
		return identity.ErrUnauthenticated
	}
	if (p.Kind != identity.User && p.Kind != identity.Team) || p.TokenID != "" || p.CampaignID == "" || p.TeamID == "" {
		return identity.ErrForbidden
	}
	if s.coordinator != nil {
		return s.coordinator.Run(ctx, id, func(inner context.Context) error { return s.activate(inner, p, id) })
	}
	if s.gate != nil {
		s.gate.Lock()
		defer s.gate.Unlock()
	}
	return s.activate(ctx, p, id)
}
func (s *Service) activate(ctx context.Context, p identity.Principal, id string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a, err := s.assignments.GetAssignment(ctx, id)
	if err != nil {
		return err
	}
	if a.TeamID != p.TeamID || a.CampaignID != p.CampaignID {
		return identity.ErrForbidden
	}
	suspended, err := s.store.ActivateAssignmentWithDeadline(ctx, p.CampaignID, p.TeamID, id, s.now().Add(s.ttl))
	if err != nil {
		return err
	}
	// The transaction already queued revocation durably. A failed fast path is
	// retried by access.ReconcileRevocations and cannot undo the committed switch.
	if s.access != nil {
		for _, oldID := range suspended {
			if err := s.access.RevokeAccess(ctx, oldID); err != nil {
				log.Printf("activate assignment=%s pending access revocation: %v", oldID, err)
			}
		}
	}
	return nil
}

// WithAccessRevoker installs the explicit inner revoker owned by the same team
// scope. Configure before serving requests.
func (s *Service) WithAccessRevoker(r AccessRevoker) *Service { s.access = r; return s }

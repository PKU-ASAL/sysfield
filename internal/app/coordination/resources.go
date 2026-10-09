package coordination

import (
	"context"
	"errors"
	"sync"
)

// ParticipantScope atomically owns all teams sharing a match; either seat
// conflicts with other work involving that participant.
type ParticipantScope struct {
	CampaignID string
	TeamIDs    [2]string
}

// Normalized makes the immutable participant set independent of seat order.
func (s ParticipantScope) Normalized() ParticipantScope {
	if s.TeamIDs[0] == "" || (s.TeamIDs[1] != "" && s.TeamIDs[1] < s.TeamIDs[0]) {
		s.TeamIDs[0], s.TeamIDs[1] = s.TeamIDs[1], s.TeamIDs[0]
	}
	return s
}
func (s ParticipantScope) Conflicts(other ParticipantScope) bool {
	if s.CampaignID != other.CampaignID {
		return false
	}
	for _, a := range s.TeamIDs {
		for _, b := range other.TeamIDs {
			if a != "" && a == b {
				return true
			}
		}
	}
	return false
}

// ResourceCoordinator coordinates campaign-wide transitions against team work.
// It is non-reentrant: callbacks must call explicit inner application methods.
type ResourceCoordinator interface {
	RunParticipants(context.Context, ParticipantScope, func(context.Context) error) error
	RunCampaign(context.Context, string, func(context.Context) error) error
}

type request struct {
	scope     ParticipantScope
	exclusive bool
	ready     chan struct{}
}

// Resources grants nonconflicting work concurrently, preserving FIFO among
// conflicting requests. A queued campaign writer prevents later team readers
// from overtaking it. All idle bookkeeping is removed on release/cancellation.
// This is single-process coordination, never a multi-replica lock.
type Resources struct {
	mu              sync.Mutex
	pending, active []*request
}

func NewResources() *Resources { return &Resources{} }
func (c *Resources) RunParticipants(ctx context.Context, s ParticipantScope, fn func(context.Context) error) error {
	s = s.Normalized()
	if s.CampaignID == "" || s.TeamIDs[0] == "" {
		return errors.New("coordination: campaign and team required")
	}
	if s.TeamIDs[0] == s.TeamIDs[1] {
		return errors.New("coordination: duplicate participant")
	}
	return c.run(ctx, &request{scope: s, ready: make(chan struct{})}, fn)
}
func (c *Resources) RunCampaign(ctx context.Context, id string, fn func(context.Context) error) error {
	if id == "" {
		return errors.New("coordination: campaign required")
	}
	return c.run(ctx, &request{scope: ParticipantScope{CampaignID: id}, exclusive: true, ready: make(chan struct{})}, fn)
}
func conflict(a, b *request) bool {
	return a.scope.CampaignID == b.scope.CampaignID && (a.exclusive || b.exclusive || a.scope.Conflicts(b.scope))
}
func (c *Resources) run(ctx context.Context, r *request, fn func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	c.pending = append(c.pending, r)
	c.dispatch()
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.pending = removeRequest(c.pending, r)
		c.active = removeRequest(c.active, r)
		c.dispatch()
		c.mu.Unlock()
	}()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.ready:
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn(ctx)
}
func (c *Resources) dispatch() {
	remaining := c.pending[:0]
	for _, r := range c.pending {
		blocked := false
		for _, a := range c.active {
			if conflict(r, a) {
				blocked = true
				break
			}
		}
		if !blocked {
			for _, earlier := range remaining {
				if conflict(r, earlier) {
					blocked = true
					break
				}
			}
		}
		if blocked {
			remaining = append(remaining, r)
		} else {
			c.active = append(c.active, r)
			close(r.ready)
		}
	}
	// Clear removed pointers so empty queues retain no resource identities.
	clear(c.pending[len(remaining):])
	c.pending = remaining
	if len(c.pending) == 0 {
		c.pending = nil
	}
}
func removeRequest(items []*request, r *request) []*request {
	for i, v := range items {
		if v == r {
			copy(items[i:], items[i+1:])
			items[len(items)-1] = nil
			items = items[:len(items)-1]
			break
		}
	}
	if len(items) == 0 {
		return nil
	}
	return items
}

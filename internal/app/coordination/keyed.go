package coordination

import (
	"context"
	"sync"
)

type waiter struct {
	ready     chan struct{}
	cancelled bool
}
type scope struct {
	queue   []*waiter
	running bool
	owner   *waiter
}

// Keyed is a fair FIFO coordinator. Each scope has one active mutation; scope
// keys are independent. This is deliberately single-process and is the R5
// compatibility implementation until R6 adds durable worker ownership.
type Keyed struct {
	mu     sync.Mutex
	scopes map[string]*scope
}

func NewKeyed() *Keyed { return &Keyed{scopes: make(map[string]*scope)} }

func (c *Keyed) Run(ctx context.Context, key string, fn func(context.Context) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w := &waiter{ready: make(chan struct{})}
	c.mu.Lock()
	s := c.scopes[key]
	if s == nil {
		s = &scope{}
		c.scopes[key] = s
	}
	s.queue = append(s.queue, w)
	c.grantLocked(s)
	c.mu.Unlock()
	select {
	case <-w.ready:
		if err := ctx.Err(); err != nil {
			c.release(key, w)
			return err
		}
		defer c.release(key, w)
		return fn(ctx)
	case <-ctx.Done():
		c.mu.Lock()
		if s.owner == w {
			s.running = false
			s.owner = nil
			c.grantLocked(s)
		} else {
			w.cancelled = true
			c.grantLocked(s)
		}
		if !s.running && len(s.queue) == 0 {
			delete(c.scopes, key)
		}
		c.mu.Unlock()
		return ctx.Err()
	}
}

func (c *Keyed) grantLocked(s *scope) {
	if s.running {
		return
	}
	for len(s.queue) > 0 {
		w := s.queue[0]
		s.queue = s.queue[1:]
		if w.cancelled {
			continue
		}
		s.running = true
		s.owner = w
		close(w.ready)
		return
	}
}

func (c *Keyed) release(key string, w *waiter) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.scopes[key]
	if s == nil {
		return
	}
	if s.owner == w {
		s.running = false
		s.owner = nil
		c.grantLocked(s)
	}
	if !s.running && len(s.queue) == 0 {
		delete(c.scopes, key)
	}
}

var _ Coordinator = (*Keyed)(nil)

package initialization

import (
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	ErrRetry   = errors.New("initialization step should be retried")
	ErrDiscard = errors.New("initialization job is terminal")
)

type RetryAfterError struct {
	After time.Duration
	Cause error
}

func (e *RetryAfterError) Error() string { return fmt.Sprintf("retry after %s: %v", e.After, e.Cause) }
func (e *RetryAfterError) Unwrap() error { return ErrRetry }

var sandboxExecutionLocks keyedLocks

type keyedLocks struct {
	mu      sync.Mutex
	entries map[string]*lockEntry
}

type lockEntry struct {
	mu   sync.Mutex
	refs int
}

func (k *keyedLocks) acquire(key string) func() {
	k.mu.Lock()
	if k.entries == nil {
		k.entries = make(map[string]*lockEntry)
	}
	entry := k.entries[key]
	if entry == nil {
		entry = &lockEntry{}
		k.entries[key] = entry
	}
	entry.refs++
	k.mu.Unlock()

	entry.mu.Lock()
	return func() {
		entry.mu.Unlock()
		k.mu.Lock()
		entry.refs--
		if entry.refs == 0 {
			delete(k.entries, key)
		}
		k.mu.Unlock()
	}
}

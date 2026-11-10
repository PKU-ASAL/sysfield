package httpapi

import (
	"math"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// requestBudget bounds bursts within this single control-plane process.
// It is not a distributed quota; persistent credential validity stays in PostgreSQL.
type budgetEntry struct {
	tokens            float64
	updated, timeSeen time.Time
}
type requestBudget struct {
	mu        sync.Mutex
	nextSweep time.Time
	entries   map[string]budgetEntry
}

func newRequestBudget() *requestBudget { return &requestBudget{entries: map[string]budgetEntry{}} }
func (b *requestBudget) allow(key string, limit int, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if limit <= 0 {
		return false
	}
	capacity := float64(limit)
	if strings.HasPrefix(key, "submit:") {
		capacity = 10
	}
	entry, ok := b.entries[key]
	if !ok {
		if len(b.entries) >= 10000 {
			if !now.Before(b.nextSweep) {
				b.nextSweep = now.Add(time.Minute)
				for k, v := range b.entries {
					if now.Sub(v.timeSeen) > 2*time.Minute {
						delete(b.entries, k)
					}
				}
			}
			if len(b.entries) >= 10000 {
				return false
			}
		}
		entry = budgetEntry{tokens: capacity, updated: now}
	}
	elapsed := now.Sub(entry.updated).Seconds()
	if elapsed > 0 {
		entry.tokens = math.Min(capacity, entry.tokens+elapsed*float64(limit)/60)
		entry.updated = now
	}
	entry.timeSeen = now
	allowed := entry.tokens >= 1
	if allowed {
		entry.tokens--
	}
	b.entries[key] = entry
	return allowed
}

func requestPeer(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

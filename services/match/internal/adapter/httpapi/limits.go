package httpapi

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// requestBudget bounds bursts within this single control-plane process.
// It is not a distributed quota; persistent credential validity stays in PostgreSQL.
type requestBudget struct {
	mu     sync.Mutex
	window time.Time
	counts map[string]int
}

func newRequestBudget() *requestBudget { return &requestBudget{counts: map[string]int{}} }
func (b *requestBudget) allow(key string, limit int, now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.window.IsZero() || !now.Before(b.window.Add(time.Minute)) {
		b.window = now
		b.counts = map[string]int{}
	}
	if _, ok := b.counts[key]; !ok && len(b.counts) >= 10000 {
		return false
	}
	if b.counts[key] >= limit {
		return false
	}
	b.counts[key]++
	return true
}

func requestPeer(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

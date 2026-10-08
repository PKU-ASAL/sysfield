package observationsource

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Subject is derived only from the typed Tetragon event subject, never parents.
type Subject struct {
	DockerID     string
	PIDNamespace uint64
	IsHost       bool
}
type gateIdentity struct {
	id        string
	namespace uint64
	owned     bool
}
type gateSnapshot struct {
	expires time.Time
	unowned map[Subject]bool
}
type identityGate struct {
	snapshot atomic.Pointer[gateSnapshot]
	started  sync.Once
	allowed  atomic.Uint64
	excluded atomic.Uint64
}

func (g *identityGate) allow(subject Subject) bool {
	snapshot := g.snapshot.Load()
	if snapshot == nil || !time.Now().Before(snapshot.expires) || subject.IsHost || subject.PIDNamespace == 0 || len(subject.DockerID) < 12 || len(subject.DockerID) > 64 {
		return true
	}
	return !snapshot.unowned[subject]
}
func (g *identityGate) invalidate() { g.snapshot.Store(nil) }
func (g *identityGate) publish(identities []gateIdentity, expires time.Time) {
	if len(identities) > 256 {
		g.invalidate()
		return
	}
	namespaceCount := map[uint64]int{}
	for _, identity := range identities {
		namespaceCount[identity.namespace]++
	}
	unowned := map[Subject]bool{}
	seen := map[Subject]bool{}
	for _, identity := range identities {
		if len(identity.id) != 64 || !isHex(identity.id) || identity.namespace == 0 {
			g.invalidate()
			return
		}
		for n := 12; n <= 64; n++ {
			subject := Subject{DockerID: identity.id[:n], PIDNamespace: identity.namespace}
			if seen[subject] {
				unowned[subject] = false
			} else {
				unowned[subject] = !identity.owned && namespaceCount[identity.namespace] == 1
				seen[subject] = true
			}
		}
	}
	g.snapshot.Store(&gateSnapshot{expires, unowned})
}

// StartIdentityRefresh is optional optimization, not capture authority. Failure
// removes all negative evidence and keeps existing final attribution in charge.
func (s *Source) StartIdentityRefresh(ctx context.Context) {
	s.gate.started.Do(func() {
		go s.gate.run(ctx, func(ctx context.Context) ([]gateIdentity, error) {
			return loadGateIdentities(ctx, dockerHTTP, "http://docker", namespaceIdentity)
		})
	})
}
func (s *Source) AllowBeforeQueue(subject Subject) bool {
	if s.gate.allow(subject) {
		s.gate.allowed.Add(1)
		return true
	}
	s.gate.excluded.Add(1)
	return false
}
func (g *identityGate) run(ctx context.Context, load func(context.Context) ([]gateIdentity, error)) {
	defer g.invalidate()
	for {
		if ctx.Err() != nil {
			return
		}
		attempt, cancel := context.WithTimeout(ctx, 5*time.Second)
		items, e := load(attempt)
		if e == nil && attempt.Err() != nil {
			e = attempt.Err()
		}
		cancel()
		if e != nil {
			g.invalidate()
		} else {
			g.publish(items, time.Now().Add(10*time.Second))
		}
		timer := time.NewTimer(2 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
func loadGateIdentities(ctx context.Context, client *http.Client, base string, namespace func(int64) (string, error)) ([]gateIdentity, error) {
	request, e := http.NewRequestWithContext(ctx, "GET", base+"/containers/json?all=false", nil)
	if e != nil {
		return nil, e
	}
	response, e := client.Do(request)
	if e != nil {
		return nil, e
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, fmt.Errorf("identity inventory unavailable")
	}
	raw, e := io.ReadAll(io.LimitReader(response.Body, (1<<20)+1))
	if e != nil || len(raw) > 1<<20 {
		return nil, fmt.Errorf("identity inventory exceeds budget")
	}
	var rows []struct {
		ID string `json:"Id"`
	}
	if json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) > 256 {
		return nil, fmt.Errorf("invalid identity inventory")
	}
	items := make([]gateIdentity, 0, len(rows))
	seen := map[string]bool{}
	for _, row := range rows {
		if len(row.ID) != 64 || !isHex(row.ID) || seen[row.ID] {
			return nil, fmt.Errorf("invalid container identity")
		}
		seen[row.ID] = true
		container, e := inspectContainerDetails(ctx, client, base, row.ID)
		if e != nil || container.ID != row.ID || container.State.PID <= 0 {
			return nil, fmt.Errorf("identity inventory changed")
		}
		before, e := namespace(int64(container.State.PID))
		if e != nil {
			return nil, e
		}
		after, e := namespace(int64(container.State.PID))
		if e != nil || before != after {
			return nil, fmt.Errorf("container namespace changed")
		}
		var inode uint64
		if _, e = fmt.Sscanf(before, "pid:[%d]", &inode); e != nil || fmt.Sprintf("pid:[%d]", inode) != before || inode == 0 {
			return nil, fmt.Errorf("invalid container namespace")
		}
		items = append(items, gateIdentity{row.ID, inode, container.Config.Labels["sysbox.topology"] != ""})
	}
	return items, nil
}

func (g *identityGate) metrics(w io.Writer) {
	available := 0
	if snapshot := g.snapshot.Load(); snapshot != nil && time.Now().Before(snapshot.expires) {
		available = 1
	}
	fmt.Fprintf(w, "cyberfield_observation_prequeue_gate_available %d\ncyberfield_observation_prequeue_decisions_total{decision=\"allowed\"} %d\ncyberfield_observation_prequeue_decisions_total{decision=\"excluded\"} %d\n", available, g.allowed.Load(), g.excluded.Load())
}

package observationsource

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

const aliasLimit = 10000
const aliasTTL = 5 * time.Minute

type aliasKey struct {
	prefix    string
	namespace uint64
}
type aliasEntry struct {
	fullID, topology string
	expires          time.Time
}

func namespaceIdentity(pid int64) (string, error) {
	if pid <= 0 {
		return "", fmt.Errorf("missing process identity")
	}
	return os.Readlink(filepath.Join(hostProc(), strconv.FormatInt(pid, 10), "ns", "pid"))
}
func (r *router) topologyForSubject(subject *eventProcess) string {
	if subject == nil {
		return ""
	}
	id := subject.container()
	if id == "" || len(id) == 64 || r.lookup != nil {
		return r.topologyFor(id)
	}
	key := aliasKey{id, subject.Namespaces.PID.Inum}
	now := time.Now()
	r.mu.Lock()
	if entry, ok := r.aliases[key]; ok {
		if now.Before(entry.expires) {
			r.mu.Unlock()
			return entry.topology
		}
		delete(r.aliases, key)
	}
	r.mu.Unlock()
	before, _ := namespaceIdentity(subject.PID)
	container, err := inspectContainerDetails(context.Background(), dockerHTTP, "http://docker", id)
	r.lookupFailed.Store(err != nil)
	if err != nil {
		r.unresolved.Add(1)
		return ""
	}
	topology := container.Config.Labels["sysbox.topology"]
	if !topologyPattern.MatchString(topology) {
		return ""
	}
	if err := r.saveOwnership(ownershipRecord{container.ID, topology}); err != nil {
		r.lookupFailed.Store(true)
		r.unresolved.Add(1)
		return ""
	}
	// Event namespace, subject process, and Docker's authoritative init PID must
	// describe the same namespace before and after lookup. PID alone is never a
	// cache identity; short-prefix aliases are never persisted across processes.
	expected := fmt.Sprintf("pid:[%d]", key.namespace)
	initBefore, _ := namespaceIdentity(int64(container.State.PID))
	after, _ := namespaceIdentity(subject.PID)
	initAfter, _ := namespaceIdentity(int64(container.State.PID))
	if key.namespace == 0 || before != expected || after != before || initBefore != expected || initAfter != initBefore {
		return topology
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.aliases == nil {
		r.aliases = make(map[aliasKey]aliasEntry)
	}
	if len(r.aliases) >= aliasLimit {
		for cached, value := range r.aliases {
			if !now.Before(value.expires) {
				delete(r.aliases, cached)
			}
		}
		if len(r.aliases) >= aliasLimit {
			for cached := range r.aliases {
				delete(r.aliases, cached)
				break
			}
		}
	}
	r.aliases[key] = aliasEntry{container.ID, topology, now.Add(aliasTTL)}
	return topology
}

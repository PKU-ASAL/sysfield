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
const negativeAliasTTL = 30 * time.Second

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
	if entry, ok := r.aliases[key]; ok && !subject.Namespaces.PID.IsHost {
		if now.Before(entry.expires) {
			r.mu.Unlock()
			return entry.topology
		}
		delete(r.aliases, key)
	}
	if expires, ok := r.negativeAliases[id]; ok {
		if now.Before(expires) {
			r.mu.Unlock()
			return ""
		}
		delete(r.negativeAliases, id)
	}
	r.mu.Unlock()
	container, err := inspectContainerDetails(context.Background(), dockerHTTP, "http://docker", id)
	r.lookupFailed.Store(err != nil)
	if err != nil {
		r.unresolved.Add(1)
		return ""
	}
	topology := container.Config.Labels["sysbox.topology"]
	if !topologyPattern.MatchString(topology) {
		r.rememberNegativeAlias(id, now)
		return ""
	}
	record := ownershipRecord{ContainerID: container.ID, Topology: topology, Node: nodeLabel(container)}
	if err := r.saveOwnership(record); err != nil {
		r.lookupFailed.Store(true)
		r.unresolved.Add(1)
		return ""
	}
	r.rememberNode(record)
	// The kernel event namespace and Docker's authoritative init PID must agree.
	// Event PID may be in the initial host namespace and invisible through a
	// private daemon's /proc view; numeric subject PID is not cache authority.
	// PID fallback remains stricter and unchanged. Aliases never persist.
	expected := fmt.Sprintf("pid:[%d]", key.namespace)
	initBefore, _ := namespaceIdentity(int64(container.State.PID))
	initAfter, _ := namespaceIdentity(int64(container.State.PID))
	if key.namespace == 0 || subject.Namespaces.PID.IsHost || initBefore != expected || initAfter != initBefore {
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

func (r *router) rememberNegativeAlias(id string, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.negativeAliases == nil {
		r.negativeAliases = make(map[string]time.Time)
	}
	if len(r.negativeAliases) >= aliasLimit {
		for key, expiry := range r.negativeAliases {
			if !now.Before(expiry) {
				delete(r.negativeAliases, key)
			}
		}
		if len(r.negativeAliases) >= aliasLimit {
			for key := range r.negativeAliases {
				delete(r.negativeAliases, key)
				break
			}
		}
	}
	r.negativeAliases[id] = now.Add(negativeAliasTTL)
}

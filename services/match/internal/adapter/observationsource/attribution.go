package observationsource

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"time"
)

var nodePattern = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func nodeLabel(c inspectedContainer) string {
	name := c.Config.Labels["sysbox.resource_name"]
	if c.Config.Labels["sysbox.resource_type"] != "sysbox_node" || !nodePattern.MatchString(name) {
		return ""
	}
	return name
}
func (r *router) attributeProcess(p *eventProcess) string {
	topology := r.topologyForSubject(p)
	if topology == "" {
		topology = r.topologyForProcessPID(p)
	}
	return topology
}
func (r *router) nodeForProcess(p *eventProcess, topology string) string {
	if p == nil {
		return ""
	}
	id := p.container()
	r.mu.Lock()
	if len(id) < 64 {
		entry, ok := r.aliases[aliasKey{id, p.Namespaces.PID.Inum}]
		if !ok || p.Namespaces.PID.IsHost || !time.Now().Before(entry.expires) {
			id = ""
		} else {
			id = entry.fullID
		}
	}
	record := r.nodes[id]
	r.mu.Unlock()
	if record.Topology == topology && record.Node != "" {
		return record.Node
	}
	// The same strict PID/namespace evidence as final topology attribution.
	if p.PID <= 0 || p.Namespaces.PID.Inum == 0 {
		return ""
	}
	id = pidToContainerID(strconv.FormatInt(p.PID, 10), strconv.FormatUint(p.Namespaces.PID.Inum, 10))
	r.mu.Lock()
	record = r.nodes[id]
	r.mu.Unlock()
	if record.Topology == topology {
		return record.Node
	}
	return ""
}
func (r *router) annotateNode(line string, p *eventProcess, topology string) (string, error) {
	node := r.nodeForProcess(p, topology)
	// Native protobufs cannot contain this reserved field. Strip any untrusted
	// copy in fixture/replay input instead of accepting caller-supplied identity.
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(line), &doc); err != nil {
		return "", err
	}
	for _, kind := range []string{"process_exec", "process_exit", "process_kprobe"} {
		raw, ok := doc[kind]
		if !ok {
			continue
		}
		var body map[string]json.RawMessage
		var proc map[string]json.RawMessage
		if json.Unmarshal(raw, &body) != nil || json.Unmarshal(body["process"], &proc) != nil || proc == nil {
			return "", fmt.Errorf("invalid attributed process")
		}
		delete(proc, "sysfield_node")
		delete(proc, "cyberfield_node")
		if node != "" {
			proc["sysfield_node"], _ = json.Marshal(node)
		}
		body["process"], _ = json.Marshal(proc)
		doc[kind], _ = json.Marshal(body)
		encoded, err := json.Marshal(doc)
		return string(encoded), err
	}
	return line, nil
}

// ProcessSubject is a typed subject from the in-process Tetragon subscription.
// It contains identity only, never host event payloads.
type ProcessSubject struct {
	Subject
	PID    int64
	ExecID string
}

// ShouldEncode performs the EXISTING final attribution after dequeue, before
// expensive protobuf JSON serialization. Queue callbacks remain I/O-free.
// The canonical Run path rechecks attribution and remains the sole writer.
func (s *Source) ShouldEncode(subject ProcessSubject) bool {
	// Before Run acquires sole archive ownership, use the original encoding path;
	// Run will still do final attribution. Never write ownership before the lock.
	if !s.router.capturing.Load() {
		return true
	}
	p := &eventProcess{ExecID: subject.ExecID, PID: subject.PID, Docker: subject.DockerID}
	p.Namespaces.PID.Inum = subject.PIDNamespace
	p.Namespaces.PID.IsHost = subject.IsHost
	if topologyPattern.MatchString(s.router.attributeProcess(p)) {
		s.preencoded.Add(1)
		return true
	}
	s.encodeExcluded.Add(1)
	return false
}

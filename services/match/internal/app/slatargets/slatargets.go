// Package slatargets is what the SLA collector may ask the control plane: which environments exist on which worker
// and at which addresses their nodes answer, so it can tell Prometheus what to probe. It is a read model of the
// runtime and decides nothing.
package slatargets

import "context"

// Topology is one environment on a worker and the address of each of its nodes.
type Topology struct {
	Name  string            `json:"name"`
	Nodes map[string]string `json:"nodes"`
}

// Worker is one execution host's answer. Error is set, and Topologies reflects only what was read, when the host
// could not be fully asked: the collector must not treat a missing topology as absent then.
type Worker struct {
	Worker     string     `json:"worker"`
	Error      string     `json:"error,omitempty"`
	Topologies []Topology `json:"topologies"`
}

// Reader reads every worker for the topologies whose names start with prefix. One worker failing never fails the
// others.
type Reader interface {
	SLATargets(ctx context.Context, prefix string) []Worker
}

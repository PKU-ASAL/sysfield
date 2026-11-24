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
	Worker string `json:"worker"`
	// ProbeHost is the host:port of the worker's own service probe, which Prometheus scrapes for this worker's
	// targets. Unprobed means the worker is registered but has no probe, so the control plane cannot reach its
	// environment network and must not pretend to probe it. Neither set is a single host, probed by the control
	// plane's own Blackbox.
	ProbeHost  string     `json:"probe_host,omitempty"`
	Unprobed   bool       `json:"unprobed,omitempty"`
	Error      string     `json:"error,omitempty"`
	Topologies []Topology `json:"topologies"`
}

// Reader reads every worker for the topologies whose names start with prefix. One worker failing never fails the
// others.
type Reader interface {
	SLATargets(ctx context.Context, prefix string) []Worker
}

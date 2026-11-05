package sysbox

import "time"

// cleanupReceipt is recorded owning-host evidence, not a live absence probe.
// The API remains responsible for signature validation and atomic deletion admission.
type cleanupReceipt struct {
	Version     int       `json:"version"`
	Topology    string    `json:"topology"`
	TopologyUID string    `json:"topology_uid"`
	AgentID     string    `json:"agent_id"`
	RunID       string    `json:"run_id"`
	QueuedAt    time.Time `json:"queued_at"`
	Revision    string    `json:"revision"`
	Attempt     int       `json:"attempt"`
	LeaseOwner  string    `json:"lease_owner"`
	StateSerial int64     `json:"state_serial"`
	ObservedAt  time.Time `json:"observed_at"`
	Empty       bool      `json:"empty"`
}

func (r *cleanupReceipt) valid(topology string) bool {
	return r != nil && r.Version == 1 && r.Topology == topology && r.TopologyUID != "" && r.AgentID != "" && r.RunID != "" && !r.QueuedAt.IsZero() && r.Revision != "" && r.Attempt > 0 && r.LeaseOwner != "" && r.StateSerial > 0 && !r.ObservedAt.IsZero() && !r.ObservedAt.Before(r.QueuedAt) && r.Empty
}

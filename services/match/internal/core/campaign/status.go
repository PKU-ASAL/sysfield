// Package campaign holds the convergence kernel: the expected state of one
// competition, the observed state of its topologies, and the pure function that
// decides what to do about the difference. It imports the standard library only.
package campaign

import "time"

// ConditionStatus follows the Kubernetes convention. Unknown means "not
// evaluated yet" and is deliberately distinct from False, which means
// "evaluated and failed".
type ConditionStatus string

const (
	ConditionTrue    ConditionStatus = "True"
	ConditionFalse   ConditionStatus = "False"
	ConditionUnknown ConditionStatus = "Unknown"
)

type ConditionType string

const (
	ConditionApplied     ConditionType = "Applied"
	ConditionProvisioned ConditionType = "Provisioned"
	ConditionAsserted    ConditionType = "Asserted"
	ConditionReady       ConditionType = "Ready"
)

type Condition struct {
	Type         ConditionType
	Status       ConditionStatus
	ObservedAt   time.Time
	Reason       string
	Message      string
	FailedChecks []string
}

type Phase string

const (
	PhaseConverging Phase = "converging"
	PhaseReady      Phase = "ready"
	PhaseFailed     Phase = "failed"
	PhaseDestroying Phase = "destroying"
	// PhaseDestroyed means the destroy completed: resources were released, but
	// the runtime keeps the workspace and lifecycle metadata for audit and cleanup.
	// It is not ready, not converging, and not absent.
	PhaseDestroyed Phase = "destroyed"
	// PhaseGone is authoritative absence: the runtime has no workspace pointer, no
	// committed state, no in-flight run and no placement.
	PhaseGone Phase = "gone"
	// PhaseUnknown means the runtime knows about the topology (for example a durable
	// placement) but has no local resource evidence for it. It is not absence
	// and not a verdict: the reconciler waits for the deadline.
	PhaseUnknown Phase = "unknown"
)

// Node is one running node in an observed topology, for the operational view
// (access derivation and the UI). Its State is the provider's own status text,
// passed through verbatim — sysfield never judges convergence from it; that
// is what Conditions are for.
type Node struct {
	Name    string
	Address string
	State   string
}

// TopologyStatus is the observed half of the reconciler's input. The runtime owns
// every field; sysfield never writes one. Existence is expressed only by
// Phase — PhaseGone is authoritative absence and every other phase means the
// topology exists — and readiness only by Conditions. The raw workspace
// booleans are deliberately not carried into the decision: keyed and unkeyed
// applies differ in which mutable files they publish, and that difference must
// not change convergence.
type TopologyStatus struct {
	Name       string
	Phase      Phase
	Conditions []Condition
	Nodes      []Node
	// Outputs is the scenario's declared outputs (e.g. output "web_ip"), part of
	// the "environment overview" handed to contestants alongside the credential.
	Outputs map[string]string
}

// Condition returns the named condition. found is false when the topology never
// reported it at all, which the caller must not confuse with a reported Unknown.
func (s TopologyStatus) Condition(conditionType ConditionType) (Condition, bool) {
	for _, candidate := range s.Conditions {
		if candidate.Type == conditionType {
			return candidate, true
		}
	}
	return Condition{}, false
}

func (s TopologyStatus) IsReady() bool {
	condition, found := s.Condition(ConditionReady)
	return found && condition.Status == ConditionTrue
}

// AssertionFailed reports an evaluated failure only. Unknown means the checks
// have not run yet; treating it as failure would fail every assignment during
// the converging window.
func (s TopologyStatus) AssertionFailed() bool {
	condition, found := s.Condition(ConditionAsserted)
	return found && condition.Status == ConditionFalse
}

// AssertionMessage returns the scenario author's own error_message text, which
// is the most diagnosable string available when a check fails.
func (s TopologyStatus) AssertionMessage() string {
	condition, _ := s.Condition(ConditionAsserted)
	return condition.Message
}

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
	// sysbox keeps the workspace and lifecycle metadata for audit and cleanup.
	// It is not ready, not converging, and not absent.
	PhaseDestroyed Phase = "destroyed"
	// PhaseGone is authoritative absence: sysbox has no workspace pointer, no
	// committed state, no in-flight run and no placement.
	PhaseGone Phase = "gone"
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

// TopologyStatus is the observed half of the reconciler's input. Sysbox owns
// every field here; sysfield never writes one.
type TopologyStatus struct {
	Name string
	// HasHCL only reports whether a mutable workspace pointer exists. A keyed
	// Apply deliberately never publishes that pointer, so false is the normal
	// value for a live keyed topology and must never be read as absence.
	HasHCL   bool
	HasState bool
	// ArtifactKnown records that sysbox actually observed a topology, as
	// opposed to returning a bare workspace skeleton for a name that has never
	// been applied. Existence evidence is HasHCL, HasState, an in-flight run or
	// a placement; HasHCL alone is not evidence of absence when false.
	ArtifactKnown    bool
	ObservedRevision string
	// ActiveRunID and ActiveRevision identify the run currently converging the
	// topology. A non-empty ActiveRunID means the topology is in flight and the
	// reconciler must wait rather than create or rebuild it.
	ActiveRunID    string
	ActiveRevision string
	// PlacementAgentID is the agent the topology is durably placed on. It is
	// existence evidence by itself and proves the topology is not gone.
	PlacementAgentID string
	Phase            Phase
	DeadlineAt       time.Time
	Conditions       []Condition
	Nodes            []Node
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

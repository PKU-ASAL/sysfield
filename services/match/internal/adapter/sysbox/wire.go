package sysbox

import (
	"fmt"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

// topologyWire is the JSON body of GET /v1/topologies/{name}: a workspace.Info
// object wrapping its status (api/sysbox.v1.yaml components/schemas/Topology).
//
// HasHCL only reports whether the mutable workspace pointer exists. A keyed
// Apply materializes an immutable revision without publishing that pointer, so
// has_hcl=false is normal for a live topology. The durable evidence a keyed
// Apply leaves behind is has_state, an in-flight run (active_run_id/
// active_revision) or a placement (placement_agent_id); together with phase
// they determine whether the topology exists at all.
//
// Nodes and outputs are surfaced into the core type's operational view: nodes
// feed access derivation, outputs are the scenario's declared values (e.g.
// output "web_ip") that form part of the contestant's environment overview.
type topologyWire struct {
	Name             string             `json:"name"`
	HasHCL           bool               `json:"has_hcl"`
	HasState         bool               `json:"has_state"`
	ActiveRunID      string             `json:"active_run_id"`
	ActiveRevision   string             `json:"active_revision"`
	PlacementAgentID string             `json:"placement_agent_id"`
	Status           topologyStatusWire `json:"status"`
}

// topologyStatusWire is components/schemas/TopologyStatus. deadline_at is a
// pointer so an absent field maps to time.Time's zero value rather than being
// invented as a parsed value of "".
type topologyStatusWire struct {
	ObservedRevision string            `json:"observed_revision"`
	Phase            string            `json:"phase"`
	DeadlineAt       *string           `json:"deadline_at"`
	Conditions       []conditionWire   `json:"conditions"`
	Nodes            []nodeWire        `json:"nodes"`
	Outputs          map[string]string `json:"outputs"`
}

// nodeWire is components/schemas/Node. Its State is the provider's own status
// text, passed through verbatim with no enum — the contract deliberately does
// not enumerate it because it varies by provider.
type nodeWire struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	State   string `json:"state"`
}

// conditionWire is components/schemas/Condition. observed_at is a pointer for
// the same reason deadline_at is: absence must not be mistaken for a value.
type conditionWire struct {
	Type         string   `json:"type"`
	Status       string   `json:"status"`
	ObservedAt   *string  `json:"observed_at"`
	Reason       string   `json:"reason"`
	Message      string   `json:"message"`
	FailedChecks []string `json:"failed_checks"`
}

// listTopologiesWire is the JSON body of GET /v1/topologies. sysbox returns a
// "topologies" array of objects (name + artifact_id + topology_id + has_hcl +
// has_state), not bare name strings; only the name matters to the caller.
type listTopologiesWire struct {
	Topologies []struct {
		Name string `json:"name"`
	} `json:"topologies"`
}

// applyRequestWire is the JSON body of POST /v1/topologies/{name}/apply
// (components/schemas/ApplyRequest). revision is the only required field, but
// the client always sends inputs and deadline_at as well.
type applyRequestWire struct {
	Revision   string            `json:"revision"`
	Inputs     map[string]string `json:"inputs"`
	DeadlineAt string            `json:"deadline_at"`
}

// publishRevisionRequestWire is the JSON body of POST /v1/revisions
// (components/schemas/PublishRevisionRequest). Files is a path → UTF-8 content
// map: the JSON string's bytes are the raw file bytes, so sysbox's digest over
// them matches sysfield's digest over the same bytes.
type publishRevisionRequestWire struct {
	Files map[string]string `json:"files"`
}

// publishRevisionResponseWire is the JSON body of POST /v1/revisions
// (components/schemas/PublishRevisionResponse): the content-addressed digest.
type publishRevisionResponseWire struct {
	Revision string `json:"revision"`
}

// toCore maps the wire Topology into the campaign kernel's view.
//
// The three-valued ConditionStatus is a straight cast: "Unknown" stays Unknown
// and "False" stays False, never collapsed into one another. That distinction
// is the single most important property here — the reconciler must be able to
// tell "not evaluated yet" from "evaluated and failed". A field the wire omits
// maps to the core type's zero value; nothing is invented.
func (t topologyWire) toCore() (*campaign.TopologyStatus, error) {
	deadline, err := parseOptionalTime(t.Status.DeadlineAt)
	if err != nil {
		return nil, err
	}

	conditions := make([]campaign.Condition, 0, len(t.Status.Conditions))
	for _, c := range t.Status.Conditions {
		cond, err := c.toCore()
		if err != nil {
			return nil, err
		}
		conditions = append(conditions, cond)
	}

	nodes := make([]campaign.Node, 0, len(t.Status.Nodes))
	for _, n := range t.Status.Nodes {
		nodes = append(nodes, campaign.Node{
			Name:    n.Name,
			Address: n.Address,
			State:   n.State,
		})
	}

	// ArtifactKnown is not a constant: it records whether this response is
	// evidence that a topology exists at all. has_hcl alone is insufficient
	// because keyed Apply never publishes the mutable pointer, so absence must
	// be established from all durable facts together (the caller also treats
	// phase=gone as absence).
	artifactKnown := t.HasHCL || t.HasState || t.ActiveRunID != "" || t.PlacementAgentID != ""

	return &campaign.TopologyStatus{
		Name:             t.Name,
		HasHCL:           t.HasHCL,
		HasState:         t.HasState,
		ArtifactKnown:    artifactKnown,
		ObservedRevision: t.Status.ObservedRevision,
		ActiveRunID:      t.ActiveRunID,
		ActiveRevision:   t.ActiveRevision,
		PlacementAgentID: t.PlacementAgentID,
		Phase:            campaign.Phase(t.Status.Phase),
		DeadlineAt:       deadline,
		Conditions:       conditions,
		Nodes:            nodes,
		Outputs:          t.Status.Outputs,
	}, nil
}

func (c conditionWire) toCore() (campaign.Condition, error) {
	observedAt, err := parseOptionalTime(c.ObservedAt)
	if err != nil {
		return campaign.Condition{}, err
	}
	return campaign.Condition{
		Type:         campaign.ConditionType(c.Type),
		Status:       campaign.ConditionStatus(c.Status),
		ObservedAt:   observedAt,
		Reason:       c.Reason,
		Message:      c.Message,
		FailedChecks: c.FailedChecks,
	}, nil
}

// parseOptionalTime converts an absent or empty date-time to the zero
// time.Time — the core types' "absent" marker — and parses a present one as
// RFC3339. A present-but-unparseable value is a wire error, not something to
// paper over with a zero time.
func parseOptionalTime(raw *string) (time.Time, error) {
	if raw == nil || *raw == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, *raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("sysbox: parse timestamp %q: %w", *raw, err)
	}
	return t, nil
}

package sysbox

import (
	"encoding/json"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// TestTopologyWireMapsPhaseAndConditions checks that the adapter consumes only
// the readiness projection: the raw workspace booleans in the same object are
// ignored, so keyed and unkeyed applies converge identically.
func TestTopologyWireMapsPhaseAndConditions(t *testing.T) {
	raw := `{
		"name": "cf-keyed-team-g0",
		"has_hcl": false,
		"has_state": true,
		"active_run_id": "run-1",
		"active_revision": "sha256:rev-1",
		"placement_agent_id": "agent-a",
		"status": {"phase": "ready", "conditions": [{"type": "Ready", "status": "True"}]}
	}`

	var wire topologyWire
	require.NoError(t, json.Unmarshal([]byte(raw), &wire))

	status, err := wire.toCore()
	require.NoError(t, err)
	require.Equal(t, "cf-keyed-team-g0", status.Name)
	require.Equal(t, campaign.PhaseReady, status.Phase)
	require.True(t, status.IsReady())
}

// TestTopologyWirePreservesUnknownVersusFalse is the load-bearing mapping
// property: the contract's three-valued ConditionStatus must survive a
// straight cast. "Unknown" (not evaluated yet) and "False" (evaluated and
// failed) must remain distinct core values — collapsing them would make the
// reconciler treat a still-converging topology as a terminal failure.
func TestTopologyWirePreservesUnknownVersusFalse(t *testing.T) {
	wire := topologyWire{
		Name: "cf-campaign-team-deadbeef-g0",
		Status: topologyStatusWire{
			Phase: "converging",
			Conditions: []conditionWire{
				{Type: "Applied", Status: "True"},
				{Type: "Provisioned", Status: "True"},
				{Type: "Asserted", Status: "Unknown"},
				{Type: "Ready", Status: "False"},
			},
		},
	}

	status, err := wire.toCore()
	if err != nil {
		t.Fatalf("toCore: %v", err)
	}

	asserted, found := status.Condition(campaign.ConditionAsserted)
	if !found {
		t.Fatal("Asserted condition not found")
	}
	if asserted.Status != campaign.ConditionUnknown {
		t.Errorf("Asserted status = %q, want Unknown (must not collapse to False)", asserted.Status)
	}

	ready, found := status.Condition(campaign.ConditionReady)
	if !found {
		t.Fatal("Ready condition not found")
	}
	if ready.Status != campaign.ConditionFalse {
		t.Errorf("Ready status = %q, want False (must not be invented as Unknown)", ready.Status)
	}
}

// TestTopologyWirePreservesAssertionFailureDetails checks that an
// Asserted=False condition's author message and failed_checks survive the
// mapping intact — the reconciler stores the message verbatim into
// assignment_events, so any truncation here would corrupt the audit ledger.
func TestTopologyWirePreservesAssertionFailureDetails(t *testing.T) {
	wire := topologyWire{
		Name: "cf-campaign-team-deadbeef-g0",
		Status: topologyStatusWire{
			Phase: "failed",
			Conditions: []conditionWire{
				{
					Type:         "Asserted",
					Status:       "False",
					Reason:       "CheckFailed",
					Message:      "the flag file is missing",
					FailedChecks: []string{"flag-file", "port-open"},
				},
			},
		},
	}

	status, err := wire.toCore()
	if err != nil {
		t.Fatalf("toCore: %v", err)
	}

	cond, found := status.Condition(campaign.ConditionAsserted)
	if !found {
		t.Fatal("Asserted condition not found")
	}
	if cond.Status != campaign.ConditionFalse {
		t.Errorf("Asserted status = %q, want False", cond.Status)
	}
	if cond.Message != "the flag file is missing" {
		t.Errorf("message = %q, want the author's error_message verbatim", cond.Message)
	}
	if len(cond.FailedChecks) != 2 || cond.FailedChecks[0] != "flag-file" || cond.FailedChecks[1] != "port-open" {
		t.Errorf("failed_checks = %v, want [flag-file port-open]", cond.FailedChecks)
	}
}

// TestTopologyWireDoesNotInventMissingStatus checks that a condition whose
// status is omitted maps to the empty ConditionStatus, not to Unknown or
// False. Inventing either would be exactly the information fabrication the
// mapping is forbidden from doing.
func TestTopologyWireDoesNotInventMissingStatus(t *testing.T) {
	wire := topologyWire{
		Name:   "cf-campaign-team-deadbeef-g0",
		Status: topologyStatusWire{Phase: "ready", Conditions: []conditionWire{{Type: "Ready"}}},
	}

	status, err := wire.toCore()
	if err != nil {
		t.Fatalf("toCore: %v", err)
	}

	cond, found := status.Condition(campaign.ConditionReady)
	if !found {
		t.Fatal("Ready condition not found")
	}
	if cond.Status != "" {
		t.Errorf("omitted status must map to the empty ConditionStatus, got %q", cond.Status)
	}
}

// TestTopologyWireSurfacesNodes checks that the wire's nodes array reaches the
// core type's operational view instead of being dropped: name, address and the
// provider's verbatim state string all survive the mapping, so access
// derivation can read node addresses out of a topology the observer reports.
func TestTopologyWireSurfacesNodes(t *testing.T) {
	wire := topologyWire{
		Name: "cf-campaign-team-deadbeef-g0",
		Status: topologyStatusWire{
			Phase: "ready",
			Nodes: []nodeWire{
				{Name: "web", Address: "10.0.1.10", State: "running"},
				{Name: "db", Address: "10.0.1.11", State: "created"},
			},
		},
	}

	status, err := wire.toCore()
	if err != nil {
		t.Fatalf("toCore: %v", err)
	}

	require.Len(t, status.Nodes, 2)
	require.Equal(t, campaign.Node{Name: "web", Address: "10.0.1.10", State: "running"}, status.Nodes[0])
	require.Equal(t, campaign.Node{Name: "db", Address: "10.0.1.11", State: "created"}, status.Nodes[1])
}

// TestTopologyWireAbsentNodesMapsToEmptySlice checks that a topology with no
// nodes field maps to an empty (non-nil) slice, never a nil one.
func TestTopologyWireAbsentNodesMapsToEmptySlice(t *testing.T) {
	wire := topologyWire{
		Name:   "cf-campaign-team-deadbeef-g0",
		Status: topologyStatusWire{Phase: "ready"},
	}

	status, err := wire.toCore()
	if err != nil {
		t.Fatalf("toCore: %v", err)
	}

	require.NotNil(t, status.Nodes)
	require.Len(t, status.Nodes, 0)
}

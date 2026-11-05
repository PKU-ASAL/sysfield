package sysbox

import (
	"encoding/json"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// TestTopologyWireParsesKeyedDurableEvidence checks the top-level fields that
// make a keyed topology observable. sysbox's workspace.Info carries
// active_run_id, active_revision and placement_agent_id beside has_hcl and
// has_state; these three are the existence evidence a keyed Apply leaves
// behind when it deliberately does not publish a mutable workspace pointer.
func TestTopologyWireParsesKeyedDurableEvidence(t *testing.T) {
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
	require.Equal(t, "run-1", status.ActiveRunID)
	require.Equal(t, "sha256:rev-1", status.ActiveRevision)
	require.Equal(t, "agent-a", status.PlacementAgentID)
	require.False(t, status.HasHCL)
	require.True(t, status.HasState)
	require.True(t, status.ArtifactKnown, "committed state is observed evidence")
	require.True(t, status.IsReady())
}

// TestTopologyWireArtifactKnownRequiresEvidence checks that ArtifactKnown is a
// fact about the observation, not a constant. A wire object with no HCL, no
// state, no in-flight run and no placement is a bare workspace skeleton, not
// an observed topology. Keeping this false is what lets the client distinguish
// "never created" from "keyed topology without a workspace pointer".
func TestTopologyWireArtifactKnownRequiresEvidence(t *testing.T) {
	empty := topologyWire{Name: "cf-never-applied", Status: topologyStatusWire{Phase: "converging"}}
	status, err := empty.toCore()
	require.NoError(t, err)
	require.False(t, status.ArtifactKnown)

	for name, wire := range map[string]topologyWire{
		"hcl":       {HasHCL: true},
		"state":     {HasState: true},
		"active":    {ActiveRunID: "run-1"},
		"placement": {PlacementAgentID: "agent-a"},
	} {
		t.Run(name, func(t *testing.T) {
			status, err := wire.toCore()
			require.NoError(t, err)
			require.True(t, status.ArtifactKnown)
		})
	}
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
			ObservedRevision: "rev-1",
			Phase:            "converging",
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

// TestTopologyWireDeadlineAt checks both deadline_at shapes: present parses to
// the exact instant, absent maps to the zero time.Time.
func TestTopologyWireDeadlineAt(t *testing.T) {
	present := "2026-09-04T10:00:00Z"
	wire := topologyWire{
		Name:   "cf-campaign-team-deadbeef-g0",
		Status: topologyStatusWire{Phase: "ready", DeadlineAt: &present},
	}

	status, err := wire.toCore()
	if err != nil {
		t.Fatalf("toCore: %v", err)
	}
	want := time.Date(2026, 9, 4, 10, 0, 0, 0, time.UTC)
	if !status.DeadlineAt.Equal(want) {
		t.Errorf("deadline_at = %v, want %v", status.DeadlineAt, want)
	}

	absent := topologyWire{
		Name:   "cf-campaign-team-deadbeef-g0",
		Status: topologyStatusWire{Phase: "ready"},
	}
	status, err = absent.toCore()
	if err != nil {
		t.Fatalf("toCore: %v", err)
	}
	if !status.DeadlineAt.IsZero() {
		t.Errorf("absent deadline_at must map to the zero time, got %v", status.DeadlineAt)
	}
}

// TestTopologyWireRejectsMalformedDeadline checks that a present-but-
// unparseable date-time is a wire error rather than silently dropped.
func TestTopologyWireRejectsMalformedDeadline(t *testing.T) {
	bad := "not-a-time"
	wire := topologyWire{
		Name:   "cf-campaign-team-deadbeef-g0",
		Status: topologyStatusWire{Phase: "ready", DeadlineAt: &bad},
	}

	if _, err := wire.toCore(); err == nil {
		t.Fatal("expected an error for a malformed deadline_at")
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

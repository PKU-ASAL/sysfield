package sysbox

import (
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
)

// newTestClient serves handler on an in-process httptest server and returns a
// Client pointed at it. No test reaches a real network: the server's address
// is a local loopback listener owned by httptest.
func newTestClient(t *testing.T, handler http.Handler, applyTTL time.Duration) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client, err := NewClient(srv.URL)
	if err != nil {
		t.Fatalf("NewClient(%q): %v", srv.URL, err)
	}
	return client
}

func TestObserveReturnsMappedStatus(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/v1/topologies/cf-campaign-team-deadbeef-g0" {
			t.Errorf("path = %s, want /v1/topologies/cf-campaign-team-deadbeef-g0", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		ioWrite(t, w, `{
			"name": "cf-campaign-team-deadbeef-g0",
			"has_hcl": true,
			"status": {
				"observed_revision": "rev-1",
				"phase": "converging",
				"deadline_at": "2026-09-04T10:00:00Z",
				"conditions": [
					{"type": "Applied", "status": "True"},
					{"type": "Provisioned", "status": "True"},
					{"type": "Asserted", "status": "False", "reason": "CheckFailed", "message": "the flag file is missing", "failed_checks": ["flag-file"]},
					{"type": "Ready", "status": "Unknown"}
				]
			}
		}`)
	}), time.Minute)

	status, err := client.Observe(t.Context(), "cf-campaign-team-deadbeef-g0")
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if status == nil {
		t.Fatal("Observe returned nil status for a 200")
	}
	if status.Name != "cf-campaign-team-deadbeef-g0" {
		t.Errorf("Name = %q", status.Name)
	}
	if status.ObservedRevision != "rev-1" {
		t.Errorf("ObservedRevision = %q, want rev-1", status.ObservedRevision)
	}
	if status.Phase != campaign.PhaseConverging {
		t.Errorf("Phase = %q, want converging", status.Phase)
	}

	asserted, found := status.Condition(campaign.ConditionAsserted)
	if !found {
		t.Fatal("Asserted condition not found")
	}
	if asserted.Status != campaign.ConditionFalse {
		t.Errorf("Asserted status = %q, want False", asserted.Status)
	}
	if asserted.Message != "the flag file is missing" {
		t.Errorf("Asserted message = %q, want author's error_message verbatim", asserted.Message)
	}
	if len(asserted.FailedChecks) != 1 || asserted.FailedChecks[0] != "flag-file" {
		t.Errorf("Asserted failed_checks = %v, want [flag-file]", asserted.FailedChecks)
	}

	ready, found := status.Condition(campaign.ConditionReady)
	if !found {
		t.Fatal("Ready condition not found")
	}
	if ready.Status != campaign.ConditionUnknown {
		t.Errorf("Ready status = %q, want Unknown (distinct from False)", ready.Status)
	}
}

func TestObserveNotFoundReturnsNil(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}), time.Minute)

	status, err := client.Observe(t.Context(), "cf-missing")
	if err != nil {
		t.Fatalf("Observe returned an error for 404: %v", err)
	}
	if status != nil {
		t.Fatalf("Observe returned %+v for 404, want nil", status)
	}
}

func TestObserveReturnsNilWhenNoTopologyEvidence(t *testing.T) {
	// A 200 carrying neither HCL, state, an in-flight run nor a placement is a
	// bare workspace skeleton for a topology that was never applied. That is
	// the only 200 shape that reads as "does not exist" so the reconciler
	// creates it. has_hcl=false alone is not absence: keyed Apply always
	// reports it false even for a live, ready topology.
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		ioWrite(t, w, `{"name": "cf-never-applied", "has_hcl": false, "has_state": false, "status": {"phase": "converging"}}`)
	}), time.Minute)

	status, err := client.Observe(t.Context(), "cf-never-applied")
	if err != nil {
		t.Fatalf("Observe returned an error for a topology with no evidence: %v", err)
	}
	if status != nil {
		t.Fatalf("Observe returned %+v for a topology with no evidence, want nil", status)
	}
}

func TestObserveReturnsNilWhenPhaseGone(t *testing.T) {
	// phase=gone is authoritative absence even when has_hcl is true: sysbox
	// deletes metadata only after a confirmed destroy, and a completed destroy
	// is not an Applied verdict.
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		ioWrite(t, w, `{"name": "cf-destroyed", "has_hcl": true, "has_state": false, "status": {"phase": "gone"}}`)
	}), time.Minute)

	status, err := client.Observe(t.Context(), "cf-destroyed")
	if err != nil {
		t.Fatalf("Observe returned an error for phase=gone: %v", err)
	}
	if status != nil {
		t.Fatalf("Observe returned %+v for phase=gone, want nil", status)
	}
}

func TestObserveReturnsStatusForDestroyedTopology(t *testing.T) {
	// A completed destroy keeps the workspace and lifecycle metadata: it is not
	// absent, so Observe must return the status with phase=destroyed rather than
	// treating the topology as never-created.
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		ioWrite(t, w, `{"name": "cf-released", "has_hcl": true, "has_state": true, "status": {"phase": "destroyed", "conditions": []}}`)
	}), time.Minute)

	status, err := client.Observe(t.Context(), "cf-released")
	if err != nil {
		t.Fatalf("Observe returned an error for phase=destroyed: %v", err)
	}
	if status == nil {
		t.Fatal("Observe returned nil for phase=destroyed, want a released status")
	}
	if status.Phase != campaign.PhaseDestroyed {
		t.Fatalf("phase = %q, want %q", status.Phase, campaign.PhaseDestroyed)
	}
}

func TestObserveReturnsStatusForKeyedTopologyWithoutHCL(t *testing.T) {
	// This is the deployed keyed-Apply shape: the immutable revision is
	// materialized under runs/, the mutable workspace pointer is deliberately
	// never published, so has_hcl=false while committed state and a ready
	// topology exist. Returning nil here made the platform create a duplicate
	// topology and never observe readiness.
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		ioWrite(t, w, `{
			"name": "cf-keyed-team-g0",
			"has_hcl": false,
			"has_state": true,
			"active_revision": "sha256:rev-1",
			"status": {
				"observed_revision": "sha256:rev-1",
				"phase": "ready",
				"conditions": [
					{"type": "Applied", "status": "True"},
					{"type": "Provisioned", "status": "True"},
					{"type": "Asserted", "status": "True"},
					{"type": "Ready", "status": "True"}
				]
			}
		}`)
	}), time.Minute)

	status, err := client.Observe(t.Context(), "cf-keyed-team-g0")
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if status == nil {
		t.Fatal("Observe returned nil for a keyed topology with committed state")
	}
	if status.HasHCL {
		t.Errorf("HasHCL = true, want false for keyed Apply")
	}
	if !status.HasState {
		t.Error("HasState = false, want true")
	}
	if !status.ArtifactKnown {
		t.Error("ArtifactKnown = false, want true for an observed topology")
	}
	if status.Phase != campaign.PhaseReady {
		t.Errorf("Phase = %q, want ready", status.Phase)
	}
	if !status.IsReady() {
		t.Error("IsReady() = false, want true")
	}
}

func TestObserveReturnsStatusWhileKeyedApplyIsInFlight(t *testing.T) {
	// Before the first state is committed, the in-flight run is the only
	// durable evidence that the topology exists. The reconciler must observe
	// it and wait, not treat it as absent and create a second generation.
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		ioWrite(t, w, `{
			"name": "cf-keyed-team-g0",
			"has_hcl": false,
			"has_state": false,
			"active_run_id": "run-1",
			"active_revision": "sha256:rev-1",
			"status": {"phase": "converging"}
		}`)
	}), time.Minute)

	status, err := client.Observe(t.Context(), "cf-keyed-team-g0")
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if status == nil {
		t.Fatal("Observe returned nil while a keyed apply run was in flight")
	}
	if status.ActiveRunID != "run-1" {
		t.Errorf("ActiveRunID = %q, want run-1", status.ActiveRunID)
	}
	if status.ActiveRevision != "sha256:rev-1" {
		t.Errorf("ActiveRevision = %q, want sha256:rev-1", status.ActiveRevision)
	}
	if status.Phase != campaign.PhaseConverging {
		t.Errorf("Phase = %q, want converging", status.Phase)
	}
}

func TestObserveReturnsStatusForPlacedTopologyWithoutLocalEvidence(t *testing.T) {
	// A remote placement is durable existence evidence by itself. sysbox
	// reports phase=unknown (owning agent not observed) rather than gone in
	// this shape, and the platform must not read it as absent.
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		ioWrite(t, w, `{
			"name": "cf-remote-team-g0",
			"has_hcl": false,
			"has_state": false,
			"placement_agent_id": "agent-a",
			"status": {"phase": "unknown"}
		}`)
	}), time.Minute)

	status, err := client.Observe(t.Context(), "cf-remote-team-g0")
	if err != nil {
		t.Fatalf("Observe: %v", err)
	}
	if status == nil {
		t.Fatal("Observe returned nil for a topology with a durable placement")
	}
	if status.PlacementAgentID != "agent-a" {
		t.Errorf("PlacementAgentID = %q, want agent-a", status.PlacementAgentID)
	}
}

func TestObserveServerErrorReturnsError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}), time.Minute)

	status, err := client.Observe(t.Context(), "cf-boom")
	if err == nil {
		t.Fatal("Observe returned nil error for a 500")
	}
	if status != nil {
		t.Fatalf("Observe returned a status alongside an error: %+v", status)
	}
}

func TestObserveMalformedBodyReturnsError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		ioWrite(t, w, `{"name": "cf-x", "status": {`)
	}), time.Minute)

	if _, err := client.Observe(t.Context(), "cf-x"); err == nil {
		t.Fatal("Observe returned nil error for a malformed body")
	}
}

func TestListManagedUsesPrefix(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", r.Method)
		}
		if r.URL.Path != "/v1/topologies" {
			t.Errorf("path = %s, want /v1/topologies", r.URL.Path)
		}
		if got := r.URL.Query().Get("prefix"); got != "cf-" {
			t.Errorf("prefix = %q, want cf-", got)
		}
		w.Header().Set("Content-Type", "application/json")
		ioWrite(t, w, `{"topologies": [{"name": "cf-a"}, {"name": "cf-b"}]}`)
	}), time.Minute)

	names, err := client.ListManaged(t.Context(), "cf-")
	if err != nil {
		t.Fatalf("ListManaged: %v", err)
	}
	if len(names) != 2 || names[0] != "cf-a" || names[1] != "cf-b" {
		t.Errorf("names = %v, want [cf-a cf-b]", names)
	}
}

func TestListManagedEmptyResult(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		ioWrite(t, w, `{"topologies": []}`)
	}), time.Minute)

	names, err := client.ListManaged(t.Context(), "cf-")
	if err != nil {
		t.Fatalf("ListManaged: %v", err)
	}
	if len(names) != 0 {
		t.Errorf("names = %v, want empty", names)
	}
}

func TestApplySendsRequestFields(t *testing.T) {
	var got struct {
		Revision   string            `json:"revision"`
		Inputs     map[string]string `json:"inputs"`
		DeadlineAt string            `json:"deadline_at"`
	}
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/v1/topologies/cf-x/apply" {
			t.Errorf("path = %s, want /v1/topologies/cf-x/apply", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
		ioWrite(t, w, `{"run_id":"run-1"}`)
	}), 10*time.Minute)

	// Pin the clock so deadline_at is deterministic.
	fixed := time.Date(2026, 9, 4, 12, 0, 0, 0, time.UTC)

	_, err := client.SubmitApply(t.Context(), reconcile.ApplyRequest{Topology: "cf-x", OperationKey: "apply-key", Revision: "sha256:rev-abc", Inputs: map[string]string{"canary": "secret"}, Deadline: fixed.Add(10 * time.Minute)})
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}

	if got.Revision != "sha256:rev-abc" {
		t.Errorf("revision = %q, want rev-abc", got.Revision)
	}
	if got.Inputs["canary"] != "secret" {
		t.Errorf("inputs = %v, want canary=secret", got.Inputs)
	}
	if got.DeadlineAt != "2026-09-04T12:10:00Z" {
		t.Errorf("deadline_at = %q, want 2026-09-04T12:10:00Z", got.DeadlineAt)
	}
}

func TestApplyNilInputsStillSendsAnObject(t *testing.T) {
	var raw map[string]any
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&raw); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.WriteHeader(http.StatusAccepted)
		ioWrite(t, w, `{"run_id":"run-1"}`)
	}), time.Minute)

	if _, err := client.SubmitApply(t.Context(), reconcile.ApplyRequest{Topology: "cf-x", OperationKey: "apply-key", Revision: "sha256:rev-abc", Deadline: time.Now().Add(time.Minute)}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	inputs, ok := raw["inputs"].(map[string]any)
	if !ok {
		t.Fatalf("inputs = %v (%T), want a JSON object, not null", raw["inputs"], raw["inputs"])
	}
	if len(inputs) != 0 {
		t.Errorf("inputs = %v, want empty object", inputs)
	}
}

func TestDestroyIssuesDestroyPath(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/v1/topologies/cf-x/destroy" {
			t.Errorf("path = %s, want /v1/topologies/cf-x/destroy", r.URL.Path)
		}
		w.WriteHeader(http.StatusAccepted)
		ioWrite(t, w, `{"run_id":"run-1"}`)
	}), time.Minute)

	if _, err := client.SubmitDestroy(t.Context(), reconcile.DestroyRequest{Topology: "cf-x", OperationKey: "destroy-key"}); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
}

func TestDestroyServerErrorReturnsError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusInternalServerError)
	}), time.Minute)

	if _, err := client.SubmitDestroy(t.Context(), reconcile.DestroyRequest{Topology: "cf-x", OperationKey: "destroy-key"}); err == nil {
		t.Fatal("Destroy returned nil error for a 500")
	}
}

func TestDeleteNeverForcesMetadataRemoval(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("method = %s, want DELETE", r.Method)
		}
		if r.URL.Path != "/v1/topologies/cf-x" {
			t.Errorf("path = %s, want /v1/topologies/cf-x", r.URL.Path)
		}
		if r.URL.Query().Get("force") != "" {
			t.Errorf("force = %q, want absent", r.URL.Query().Get("force"))
		}
		w.WriteHeader(http.StatusOK)
	}), time.Minute)

	if err := client.DeleteMetadata(t.Context(), "cf-x"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
}

func TestDeleteNotFoundIsIdempotentSuccess(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "not found", http.StatusNotFound)
	}), time.Minute)

	if err := client.DeleteMetadata(t.Context(), "cf-x"); err != nil {
		t.Fatalf("Delete should treat 404 as success: %v", err)
	}
}

func TestDeleteServerErrorReturnsError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusInternalServerError)
	}), time.Minute)

	if err := client.DeleteMetadata(t.Context(), "cf-x"); err == nil {
		t.Fatal("Delete returned nil error for a 500")
	}
}

func TestNewClientRejectsInvalidBaseURL(t *testing.T) {
	if _, err := NewClient("://bad"); err == nil {
		t.Error("NewClient accepted a malformed URL")
	}
	if _, err := NewClient("ftp://example.com"); err == nil {
		t.Error("NewClient accepted a non-http scheme")
	}
	if _, err := NewClient("http://"); err == nil {
		t.Error("NewClient accepted a URL with no host")
	}
}

func TestPublishSendsRawBytesAsUTF8TextAndReturnsRevision(t *testing.T) {
	var got struct {
		Files map[string]string `json:"files"`
	}
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if r.URL.Path != "/v1/revisions" {
			t.Errorf("path = %s, want /v1/revisions", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		ioWrite(t, w, `{"revision": "sha256:deadbeef"}`)
	}), time.Minute)

	files := map[string][]byte{
		"main.hcl":             []byte(`variable "flag" { sensitive = true }`),
		"modules/web/main.hcl": []byte(`module "web" {}`),
	}

	revision, err := client.Publish(t.Context(), files)
	if err != nil {
		t.Fatalf("Publish: %v", err)
	}
	if revision != "sha256:deadbeef" {
		t.Errorf("revision = %q, want sha256:deadbeef", revision)
	}

	require.Len(t, got.Files, len(files))
	for path, original := range files {
		gotText, ok := got.Files[path]
		if !ok {
			t.Errorf("files[%q] missing from request body", path)
			continue
		}
		// The JSON string's bytes must be the raw file bytes, so sysbox digests
		// exactly what sysfield digested — not a base64 re-encoding of it.
		if gotText != string(original) {
			t.Errorf("files[%q] = %q, want %q", path, gotText, string(original))
		}
	}
}

func TestPublishNonCreatedReturnsError(t *testing.T) {
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}), time.Minute)

	if _, err := client.Publish(t.Context(), map[string][]byte{"main.hcl": []byte("x")}); err == nil {
		t.Fatal("Publish returned nil error for a 500")
	}
}

// ioWrite writes body to w, failing the test on error.
func ioWrite(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	if _, err := w.Write([]byte(body)); err != nil {
		t.Errorf("write response: %v", err)
	}
}

func TestSubmitDestroyDoesNotPollAcceptedRun(t *testing.T) {
	calls := 0
	client := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost {
			t.Errorf("unexpected blocking poll: %s", r.Method)
		}
		w.WriteHeader(http.StatusAccepted)
		ioWrite(t, w, `{"run_id":"run-destroy"}`)
	}), time.Minute)
	receipt, err := client.SubmitDestroy(t.Context(), reconcile.DestroyRequest{Topology: "cf-x", OperationKey: "destroy-key"})
	if err != nil || receipt.ExternalRef != "run-destroy" || calls != 1 {
		t.Fatalf("receipt=%+v calls=%d err=%v", receipt, calls, err)
	}
}

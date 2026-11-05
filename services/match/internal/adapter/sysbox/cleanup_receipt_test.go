package sysbox

import (
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
)

func validDestroyRun() map[string]any {
	receipt := map[string]any{"version": 1, "topology": "cf-a", "topology_uid": "owner", "agent_id": "host", "run_id": "run-1", "queued_at": "2026-11-05T00:00:00Z", "revision": "sha256:revision", "attempt": 1, "lease_owner": "worker", "state_serial": 2, "observed_at": "2026-11-05T00:01:00Z", "empty": true}
	return map[string]any{"id": "run-1", "topology": "cf-a", "operation_key": "k", "op": "destroy", "status": "done", "started_at": "2026-11-05T00:00:01Z", "agent_id": "host", "queued_at": "2026-11-05T00:00:00Z", "revision": "sha256:revision", "attempt": 1, "lease_owner": "worker", "cleanup": receipt}
}
func jsonBody(t *testing.T, value any) string {
	t.Helper()
	b, e := json.Marshal(value)
	require.NoError(t, e)
	return string(b)
}
func TestDestroyDoneRequiresBoundCleanupReceipt(t *testing.T) {
	for _, field := range []string{"valid", "missing", "run_id", "agent_id", "topology", "queued_at", "revision", "attempt", "lease_owner", "empty", "state_serial", "version", "observed_at"} {
		t.Run(field, func(t *testing.T) {
			run := validDestroyRun()
			receipt := run["cleanup"].(map[string]any)
			switch field {
			case "valid":
			case "missing":
				delete(run, "cleanup")
			case "empty":
				receipt[field] = false
			case "state_serial", "version", "attempt":
				receipt[field] = 0
			case "observed_at":
				receipt[field] = "0001-01-01T00:00:00Z"
			default:
				receipt[field] = "other"
			}
			c := protocolClient(t, func(*http.Request) (*http.Response, error) { return protocolResponse(200, jsonBody(t, run)), nil })
			_, err := c.ObserveOperation(t.Context(), "run-1", "cf-a", "k")
			if field == "valid" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}
func TestRunErrorCodeIsPreservedWithoutInferringCleanup(t *testing.T) {
	run := validDestroyRun()
	run["status"] = "failed"
	delete(run, "cleanup")
	run["error_code"] = "observation_unknown"
	c := protocolClient(t, func(*http.Request) (*http.Response, error) { return protocolResponse(200, jsonBody(t, run)), nil })
	got, err := c.ObserveOperation(t.Context(), "run-1", "cf-a", "k")
	require.NoError(t, err)
	require.Equal(t, "observation_unknown", got.ErrorCode)
	require.Equal(t, "failed", string(got.State))
}
func validCleanupInspection() map[string]any {
	return map[string]any{"resources": []any{}, "active_operations": []any{}, "unfinished_actions": []any{}, "state_exists": true, "metadata_exists": true, "cleanup_receipt_status": "current_recorded", "cleanup_receipt": validDestroyRun()["cleanup"], "topology_uid": "owner", "state_serial": 2}
}
func TestCleanupInspectionRequiresReceiptAndSettledJournal(t *testing.T) {
	for _, test := range []string{"valid", "missing journal", "pending journal", "missing receipt", "invalid receipt", "wrong owner", "wrong serial", "missing state"} {
		t.Run(test, func(t *testing.T) {
			wire := validCleanupInspection()
			switch test {
			case "missing journal":
				delete(wire, "unfinished_actions")
			case "pending journal":
				wire["unfinished_actions"] = []any{map[string]any{"id": "pending"}}
			case "missing receipt":
				delete(wire, "cleanup_receipt")
			case "invalid receipt":
				wire["cleanup_receipt_status"] = "stale"
			case "wrong owner":
				wire["topology_uid"] = "other"
			case "wrong serial":
				wire["state_serial"] = 3
			case "missing state":
				wire["state_exists"] = false
			}
			c := protocolClient(t, func(*http.Request) (*http.Response, error) { return protocolResponse(200, jsonBody(t, wire)), nil })
			_, err := c.InspectResources(t.Context(), "cf-a")
			if test == "valid" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestDestroyDoneRejectsContradictoryFailure(t *testing.T) {
	for _, field := range []string{"error", "error_code"} {
		t.Run(field, func(t *testing.T) {
			run := validDestroyRun()
			run[field] = "operation_failed"
			c := protocolClient(t, func(*http.Request) (*http.Response, error) { return protocolResponse(200, jsonBody(t, run)), nil })
			_, err := c.ObserveOperation(t.Context(), "run-1", "cf-a", "k")
			require.Error(t, err)
		})
	}
}

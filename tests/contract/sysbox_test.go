package contract_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pku-asal/cyberfield/internal/infra/sysbox"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

// TestSysboxProvisionContract pins the multi-step plan/run protocol the shipped
// internal/infra/sysbox client speaks today. api/sysbox.v1.yaml and
// sysbox_contract_test.go describe where that interface is going: a single
// upsert apply plus status conditions. Both are correct for their own era; this
// one goes away with the client it covers.
func TestSysboxProvisionContract(t *testing.T) {
	hcl := []byte(`resource "sysbox_network" "lab" { cidr = "10.0.0.0/24" }`)
	revision, err := scenario.NewScenarioRevision("campus", "sysbox", "topology.hcl", hcl)
	require.NoError(t, err)

	step := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step++
		switch step {
		case 1:
			require.Equal(t, http.MethodPost, r.Method)
			require.Equal(t, "/v1/topologies", r.URL.Path)
			var body map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, map[string]string{"name": "cf-box-a-g1", "hcl": string(hcl)}, body)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"cf-box-a-g1","future_field":true}`))
		case 2:
			require.Equal(t, http.MethodGet, r.Method)
			require.Equal(t, "/v1/topologies/cf-box-a-g1/hcl", r.URL.Path)
			_, _ = w.Write(hcl)
		case 3:
			require.Equal(t, http.MethodPost, r.Method)
			require.Equal(t, "/v1/topologies/cf-box-a-g1/plans", r.URL.Path)
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"plan-1","revision":"` + revision.Digest[:12] + `","status":"planned","fingerprint":{"config_sha256":"` + revision.Digest + `"},"actions":[]}`))
		case 4:
			require.Equal(t, http.MethodPost, r.Method)
			require.Equal(t, "/v1/topologies/cf-box-a-g1/apply", r.URL.Path)
			var body map[string]string
			require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
			require.Equal(t, map[string]string{"plan_id": "plan-1", "agent_id": "host-a"}, body)
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"run_id":"run-1","agent_id":"host-a"}`))
		case 5:
			require.Equal(t, http.MethodGet, r.Method)
			require.Equal(t, "/v1/runs/run-1", r.URL.Path)
			_, _ = w.Write([]byte(`{"id":"run-1","topology":"cf-box-a-g1","plan_id":"plan-1","agent_id":"host-a","status":"done"}`))
		case 6:
			require.Equal(t, http.MethodGet, r.Method)
			require.Equal(t, "/v1/topologies/cf-box-a-g1/health", r.URL.Path)
			_, _ = w.Write([]byte(`{"status":"healthy","healthy":1,"resources":[]}`))
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()

	provider, err := sysbox.NewProvider(server.URL, server.Client(), "host-a")
	require.NoError(t, err)
	op, err := provider.Provision(context.Background(), sandbox.ProvisionRequest{SandboxID: "box-a", Revision: revision, Generation: 1})
	require.NoError(t, err)
	require.Equal(t, "provision:cf-box-a-g1", op.ExternalID)
	require.Equal(t, "cf-box-a-g1", op.InstanceKey)
	require.Equal(t, sandbox.OperationPending, op.Status)

	op, err = provider.ObserveOperation(context.Background(), op)
	require.NoError(t, err)
	op, err = provider.ObserveOperation(context.Background(), op)
	require.NoError(t, err)
	require.Equal(t, "provision:cf-box-a-g1", op.ExternalID)
	op, err = provider.ObserveOperation(context.Background(), op)
	require.NoError(t, err)
	require.Equal(t, sandbox.OperationSucceeded, op.Status)

	health, err := provider.Health(context.Background(), op.Handle)
	require.NoError(t, err)
	require.Equal(t, sandbox.HealthHealthy, health.Status)
	require.Equal(t, 6, step)
}

package sysbox

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEvaluationClientReturnsBoundedCapacityEvidence(t *testing.T) {
	now := time.Date(2026, 8, 20, 1, 0, 0, 0, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/v1/evaluations", r.URL.Path)
		require.Equal(t, "Bearer token", r.Header.Get("Authorization"))
		var request struct {
			ConfigSHA256 string `json:"config_sha256"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"schema_version":1,"config_sha256":"` + request.ConfigSHA256 + `","decision":"ready","plan":{"valid":true,"applicable":true},"envelope":{"complete":true,"nodes":[{"substrate":"docker","count":3}],"vcpu":6,"memory_bytes":1610612736,"network_count":1,"attachment_count":3,"artifact_count":1},"selected_agent":{"id":"host-a","protocol":"agent.v1"},"evidence":{"resources":{"cpu":32,"memory_bytes":68719476736,"disk_bytes":1099511627776,"artifact_bytes":1073741824},"available_artifacts":3,"cpu_overcommit_ratio":4,"effective_cpu":128,"guest_exec_at":"2026-08-20T01:00:00Z","guest_file_at":"2026-08-20T01:00:00Z"},"checks":[]}`))
	}))
	defer server.Close()
	client, err := NewEvaluationClient(server.URL, server.Client(), "token", "host-a")
	require.NoError(t, err)

	result, err := client.Evaluate(context.Background(), "resource \"sysbox_node\" \"web\" {}")

	require.NoError(t, err)
	require.Equal(t, "ready", result.Decision)
	require.Equal(t, int64(32), result.PhysicalCPU)
	require.Equal(t, int64(4), result.CPUOvercommitRatio)
	require.Equal(t, int64(128), result.AvailableCPU)
	require.Equal(t, int64(6), result.RequiredCPU)
	require.Equal(t, now, result.GuestExecAt)
	require.Equal(t, "host-a", result.AgentID)
}

func TestEvaluationClientRejectsDigestAndAgentMismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"schema_version":1,"config_sha256":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","decision":"ready","plan":{"valid":true,"applicable":true},"envelope":{"complete":true},"selected_agent":{"id":"other","protocol":"agent.v1"},"evidence":{"resources":{}},"checks":[]}`))
	}))
	defer server.Close()
	client, err := NewEvaluationClient(server.URL, server.Client(), "token", "host-a")
	require.NoError(t, err)

	_, err = client.Evaluate(context.Background(), "topology")

	require.ErrorIs(t, err, ErrProtocol)
}

func TestEvaluationClientAcceptsIndeterminateResponseWithoutSelectedAgent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			ConfigSHA256 string `json:"config_sha256"`
		}
		require.NoError(t, json.NewDecoder(r.Body).Decode(&request))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"schema_version":1,"config_sha256":"` + request.ConfigSHA256 + `","decision":"indeterminate","plan":{"valid":true,"applicable":false},"envelope":{"complete":false},"evidence":{"resources":{}},"checks":[]}`))
	}))
	defer server.Close()
	client, err := NewEvaluationClient(server.URL, server.Client(), "token", "host-a")
	require.NoError(t, err)

	result, err := client.Evaluate(context.Background(), "topology")

	require.NoError(t, err)
	require.Equal(t, "indeterminate", result.Decision)
	require.Empty(t, result.AgentID)
}

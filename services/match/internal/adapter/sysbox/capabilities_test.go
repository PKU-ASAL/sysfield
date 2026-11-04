package sysbox

import (
	"context"
	"encoding/json"
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
)

func TestRuntimeCapabilityProbeFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		ok         bool
	}{
		{"supported", `{"protocol":"cyberfield-runtime-v1","durable_apply":true,"keyed_destroy":true,"cleanup_inspection":true,"single_api_execution":true,"claim_replay":true}`, 200, true},
		{"sysbox-protocol", `{"protocol":"sysbox-runtime-v1","durable_apply":true,"keyed_destroy":true,"cleanup_inspection":true,"single_api_execution":true,"claim_replay":true}`, 200, true},
		{"sysfield-protocol", `{"protocol":"sysfield-runtime-v1","durable_apply":true,"keyed_destroy":true,"cleanup_inspection":true,"single_api_execution":true,"claim_replay":true}`, 200, true},
		{"missing-claim-replay", `{"protocol":"cyberfield-runtime-v1","durable_apply":true,"keyed_destroy":true,"cleanup_inspection":true,"single_api_execution":true}`, 200, false},
		{"legacy", "{}", 404, false}, {"missing", "{}", 200, false},
		{"partial", `{"protocol":"cyberfield-runtime-v1","durable_apply":true,"keyed_destroy":true,"cleanup_inspection":false,"single_api_execution":true}`, 200, false},
		{"wrong", `{"protocol":"future","durable_apply":true,"keyed_destroy":true,"cleanup_inspection":true,"single_api_execution":true}`, 200, false},
		{"trailing", `{"protocol":"cyberfield-runtime-v1","durable_apply":true,"keyed_destroy":true,"cleanup_inspection":true,"single_api_execution":true} {}`, 200, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := protocolClient(t, func(r *http.Request) (*http.Response, error) {
				require.Equal(t, "/v1/capabilities", r.URL.Path)
				_, bounded := r.Context().Deadline()
				require.True(t, bounded)
				return protocolResponse(tc.status, tc.body), nil
			})
			err := c.CheckRuntimeCapabilities(context.Background())
			if tc.ok {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}

func TestSysboxProtocolStillRequiresEveryDurableCapability(t *testing.T) {
	for _, missing := range []string{"durable_apply", "keyed_destroy", "cleanup_inspection", "single_api_execution", "claim_replay"} {
		t.Run(missing, func(t *testing.T) {
			caps := map[string]any{"protocol": "sysbox-runtime-v1", "durable_apply": true, "keyed_destroy": true, "cleanup_inspection": true, "single_api_execution": true, "claim_replay": true}
			delete(caps, missing)
			body, err := json.Marshal(caps)
			require.NoError(t, err)
			client := protocolClient(t, func(r *http.Request) (*http.Response, error) { return protocolResponse(200, string(body)), nil })
			require.Error(t, client.CheckRuntimeCapabilities(t.Context()))
		})
	}
}

package sysbox

import (
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
)

func TestDestroyAdmissionNeverInfersCompletionFromMissingHCLOrTopology(t *testing.T) {
	for _, status := range []int{400, 404, 500} {
		calls := 0
		c := protocolClient(t, func(r *http.Request) (*http.Response, error) {
			calls++
			require.Equal(t, http.MethodPost, r.Method)
			return protocolResponse(status, `{"error":"read HCL file: no such file or directory"}`), nil
		})
		_, err := c.SubmitDestroy(t.Context(), reconcile.DestroyRequest{Topology: "cf-test", OperationKey: "destroy-key"})
		require.Error(t, err)
		require.Equal(t, 1, calls, "no untracked fallback or metadata deletion")
	}
}
func TestCleanupRefusesUnknownInventory(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{
		{404, `{}`}, {500, `{}`}, {200, `{"health":{"healthy":0}}`},
	} {
		calls := 0
		c := protocolClient(t, func(r *http.Request) (*http.Response, error) {
			calls++
			require.Equal(t, http.MethodGet, r.Method)
			require.Equal(t, "/v1/topologies/cf-test/cleanup-inspection", r.URL.Path)
			return protocolResponse(tc.status, tc.body), nil
		})
		_, err := c.InspectResources(t.Context(), "cf-test")
		require.Error(t, err)
		require.Equal(t, 1, calls)
	}
}
func TestDestroyFailedAndCancelledObservationsRemainFailures(t *testing.T) {
	for _, status := range []string{"failed", "cancelled"} {
		c := protocolClient(t, func(r *http.Request) (*http.Response, error) {
			return protocolResponse(200, `{"id":"run-1","op":"destroy","topology":"cf-test","operation_key":"key-1","status":"`+status+`"}`), nil
		})
		observed, err := c.ObserveOperation(t.Context(), "run-1", "cf-test", "key-1")
		require.NoError(t, err)
		require.NotEqual(t, reconcile.OperationStateSucceeded, observed.State)
	}
}

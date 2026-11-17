package sysbox

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

// A topology runs on exactly one host. A coordinator run has no owning host
// and no cleanup receipt, so it can never stand for a completed release.
func TestACoordinatorDestroyIsNotAccepted(t *testing.T) {
	requests := 0
	client := protocolClient(t, func(r *http.Request) (*http.Response, error) {
		requests++
		require.Equal(t, "/v1/runs/run-1", r.URL.Path, "nothing but the run may be read")
		wire := validDestroyRun()
		wire["coordinator"] = true
		return protocolResponse(http.StatusOK, jsonBody(t, wire)), nil
	})
	_, err := client.ObserveOperation(context.Background(), "run-1", "cf-a", "k")
	require.ErrorContains(t, err, "coordinator")
	require.Equal(t, 1, requests)
}

// Without the owning host's current receipt nothing else is consulted: an
// empty resource list alone never proves release.
func TestCleanupWithoutACurrentHostReceiptIsRefused(t *testing.T) {
	requests := 0
	client := protocolClient(t, func(r *http.Request) (*http.Response, error) {
		requests++
		require.Equal(t, "/v1/topologies/cf-a/cleanup-inspection", r.URL.Path, "nothing but the inspection may be read")
		inspection := validCleanupInspection()
		inspection["cleanup_receipt_status"] = "absent"
		return protocolResponse(http.StatusOK, jsonBody(t, inspection)), nil
	})
	_, err := client.InspectResources(context.Background(), "cf-a")
	require.ErrorContains(t, err, "current recorded receipt")
	require.Equal(t, 1, requests)
}

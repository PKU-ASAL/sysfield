package sysbox

import (
	"context"
	"net/http"
	"testing"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"github.com/stretchr/testify/require"
)

func TestSubmitDestroySendsStableKeyAndReturnsReceipt(t *testing.T) {
	client := protocolClient(t, func(r *http.Request) (*http.Response, error) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/v1/topologies/cf-a/destroy", r.URL.Path)
		require.Equal(t, "destroy:cf-a:1", r.Header.Get("Idempotency-Key"))
		return protocolResponse(http.StatusAccepted, `{"run_id":"run-1"}`), nil
	})
	receipt, err := client.SubmitDestroy(context.Background(), reconcile.DestroyRequest{Topology: "cf-a", OperationKey: "destroy:cf-a:1"})
	require.NoError(t, err)
	require.Equal(t, "run-1", receipt.ExternalRef)
}

func TestSubmitDestroyRejectsMalformedModernReceipt(t *testing.T) {
	for _, body := range []string{"", "{", `{}`, `{"run_id":""}`} {
		t.Run(body, func(t *testing.T) {
			client := protocolClient(t, func(*http.Request) (*http.Response, error) {
				return protocolResponse(http.StatusAccepted, body), nil
			})
			_, err := client.SubmitDestroy(context.Background(), reconcile.DestroyRequest{Topology: "cf-a", OperationKey: "k"})
			require.Error(t, err)
		})
	}
}

func TestObserveOperationMapsKnownAndUnknownStates(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   reconcile.OperationState
	}{
		{"running", reconcile.OperationStateRunning},
		{"done", reconcile.OperationStateSucceeded},
		{"failed", reconcile.OperationStateFailed},
		{"cancelled", reconcile.OperationStateCancelled},
		{"provider-new-state", reconcile.OperationStateUnknown},
	} {
		t.Run(tc.status, func(t *testing.T) {
			client := protocolClient(t, func(r *http.Request) (*http.Response, error) {
				require.Equal(t, "/v1/runs/run-1", r.URL.Path)
				return protocolResponse(http.StatusOK, `{"id":"run-1","topology":"cf-a","operation_key":"k","op":"destroy","status":"`+tc.status+`","error":"boom"}`), nil
			})
			got, err := client.ObserveOperation(context.Background(), "run-1", "cf-a", "k")
			require.NoError(t, err)
			require.Equal(t, tc.want, got.State)
			require.Equal(t, "cf-a", got.Topology)
			require.Equal(t, "k", got.OperationKey)
		})
	}
}

func TestObserveOperation404IsUnconfirmedError(t *testing.T) {
	client := protocolClient(t, func(*http.Request) (*http.Response, error) {
		return protocolResponse(http.StatusNotFound, `{"error":"unavailable"}`), nil
	})
	_, err := client.ObserveOperation(context.Background(), "run-1", "cf-a", "k")
	require.Error(t, err)
}

func TestObserveOperationRejectsWrongIdentity(t *testing.T) {
	client := protocolClient(t, func(*http.Request) (*http.Response, error) {
		return protocolResponse(http.StatusOK, `{"id":"run-1","topology":"cf-other","operation_key":"other","status":"done"}`), nil
	})
	_, err := client.ObserveOperation(context.Background(), "run-1", "cf-a", "k")
	require.Error(t, err)
}

func TestObserveOperationRejectsUnverifiableIdentity(t *testing.T) {
	client := protocolClient(t, func(*http.Request) (*http.Response, error) {
		return protocolResponse(http.StatusOK, `{"id":"run-1","status":"done"}`), nil
	})
	_, err := client.ObserveOperation(context.Background(), "run-1", "cf-a", "k")
	require.Error(t, err)
}

func TestCleanupRuntimeSeparatesInspectionAndMetadataDeletion(t *testing.T) {
	client := protocolClient(t, func(r *http.Request) (*http.Response, error) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/topologies/cf-a/cleanup-inspection":
			return protocolResponse(http.StatusOK, `{"resources":[],"active_operations":[],"state_exists":true,"metadata_exists":true}`), nil
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/topologies/cf-a":
			require.NotEqual(t, "true", r.URL.Query().Get("force"))
			return protocolResponse(http.StatusOK, `{}`), nil
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL)
			return nil, nil
		}
	})
	resources, err := client.InspectResources(context.Background(), "cf-a")
	require.NoError(t, err)
	require.Empty(t, resources)
	require.NoError(t, client.DeleteMetadata(context.Background(), "cf-a"))
}

func TestModernDestroyRejectsInvalidIdentifiersBeforeIO(t *testing.T) {
	client := protocolClient(t, func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid identity reached network")
		return nil, nil
	})
	for _, r := range []reconcile.DestroyRequest{{Topology: "../other", OperationKey: "k"}, {Topology: "cf-a", OperationKey: "bad/key"}} {
		_, err := client.SubmitDestroy(t.Context(), r)
		require.Error(t, err)
	}
}
func TestModernObservationRejectsAnotherOperationKind(t *testing.T) {
	client := protocolClient(t, func(*http.Request) (*http.Response, error) {
		return protocolResponse(200, `{"id":"run-1","topology":"cf-a","operation_key":"k","op":"apply","status":"done"}`), nil
	})
	_, err := client.ObserveOperation(t.Context(), "run-1", "cf-a", "k")
	require.Error(t, err)
}
func TestModernReceiptRejectsTrailingGarbage(t *testing.T) {
	client := protocolClient(t, func(*http.Request) (*http.Response, error) {
		return protocolResponse(202, `{"run_id":"run-1"}garbage`), nil
	})
	_, err := client.SubmitDestroy(t.Context(), reconcile.DestroyRequest{Topology: "cf-a", OperationKey: "k"})
	require.Error(t, err)
}

package sysbox

import (
	"context"
	"encoding/json"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/app/reconcile"
	"github.com/stretchr/testify/require"
	"net/http"
	"testing"
	"time"
)

func TestSubmitApplyPreservesKeyAndDeadline(t *testing.T) {
	deadline := time.Date(2030, 1, 2, 3, 4, 5, 123, time.UTC)
	c := protocolClient(t, func(r *http.Request) (*http.Response, error) {
		require.Equal(t, "apply:a:0:1", r.Header.Get("Idempotency-Key"))
		require.Equal(t, "/v1/topologies/cf-a/apply", r.URL.Path)
		var b applyRequestWire
		require.NoError(t, json.NewDecoder(r.Body).Decode(&b))
		require.Equal(t, deadline.Format(time.RFC3339Nano), b.DeadlineAt)
		require.Equal(t, "secret", b.Inputs["flag"])
		return protocolResponse(202, `{"run_id":"run-1"}`), nil
	})
	got, err := c.SubmitApply(context.Background(), reconcile.ApplyRequest{Topology: "cf-a", OperationKey: "apply:a:0:1", Revision: "sha256:abcd", Deadline: deadline, Inputs: map[string]string{"flag": "secret"}})
	require.NoError(t, err)
	require.Equal(t, "run-1", got.ExternalRef)
}
func TestObserveApplyRequiresApplyKindAndReportsHydration(t *testing.T) {
	for _, kind := range []string{"destroy", "apply"} {
		t.Run(kind, func(t *testing.T) {
			c := protocolClient(t, func(*http.Request) (*http.Response, error) {
				return protocolResponse(200, `{"id":"run-1","topology":"cf-a","operation_key":"k","op":"`+kind+`","status":"running","inputs_required":true}`), nil
			})
			o, err := c.ObserveApply(context.Background(), "run-1", "cf-a", "k")
			if kind == "destroy" {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.True(t, o.InputsRequired)
			}
		})
	}
}

// A worker that refuses admission (for example for capacity) created nothing
// and can accept the same immutable request later. It is not a payload
// conflict, which means the key is already bound to a different request.
func TestSubmitApplyDistinguishesAdmissionRefusalFromPayloadConflict(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want error
	}{
		{"capacity", `{"error":"capacity admission rejected: worker-b:capacity_cpu_insufficient"}`, reconcile.ErrApplyAdmissionRefused},
		{"payload", `{"error":"idempotency key was already used for a different request"}`, reconcile.ErrApplyPayloadConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := protocolClient(t, func(*http.Request) (*http.Response, error) {
				return protocolResponse(http.StatusConflict, tc.body), nil
			})
			_, err := c.SubmitApply(context.Background(), reconcile.ApplyRequest{Topology: "cf-a", OperationKey: "apply:a:0:1", Revision: "sha256:abcd", Deadline: time.Now()})
			require.ErrorIs(t, err, tc.want)
			if tc.want == reconcile.ErrApplyAdmissionRefused {
				require.NotErrorIs(t, err, reconcile.ErrApplyPayloadConflict)
			}
		})
	}
}

func TestSubmitApplyRejectsUnconfirmedResponses(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
	}{{200, `{"run_id":"run-1"}`}, {202, `{}`}, {202, `{"run_id":"../wrong"}`}, {404, `{}`}, {409, `{}`}, {503, `{}`}, {202, `{"run_id":"run-1"} {}`}} {
		c := protocolClient(t, func(*http.Request) (*http.Response, error) { return protocolResponse(tc.status, tc.body), nil })
		_, err := c.SubmitApply(context.Background(), reconcile.ApplyRequest{Topology: "cf-a", OperationKey: "k", Revision: "sha256:abcd", Deadline: time.Now()})
		require.Error(t, err)
	}
}

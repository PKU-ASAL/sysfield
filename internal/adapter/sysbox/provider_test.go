package sysbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/stretchr/testify/require"
)

func testRevision(t *testing.T, hcl string) core.ScenarioRevision {
	t.Helper()
	revision, err := core.NewScenarioRevision("scenario", "sysbox", "topology.hcl", []byte(hcl))
	require.NoError(t, err)
	return revision
}

func TestProvisionConflictRequiresMatchingHCLDigest(t *testing.T) {
	for _, tc := range []struct {
		name, existing string
		wantErr        error
	}{
		{name: "matching", existing: "same"},
		{name: "mismatching", existing: "different", wantErr: ErrTopologyConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodPost && r.URL.Path == "/v1/topologies":
					w.WriteHeader(http.StatusConflict)
					_, _ = w.Write([]byte(`{"error":"already exists"}`))
				case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/hcl"):
					_, _ = w.Write([]byte(tc.existing))
				case strings.HasSuffix(r.URL.Path, "/plans"):
					w.WriteHeader(http.StatusCreated)
					_, _ = w.Write([]byte(`{"id":"plan"}`))
				case strings.HasSuffix(r.URL.Path, "/apply"):
					w.WriteHeader(http.StatusAccepted)
					_, _ = w.Write([]byte(`{"run_id":"run"}`))
				default:
					t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
				}
			}))
			defer server.Close()
			provider, err := NewProvider(server.URL, server.Client(), "host")
			require.NoError(t, err)
			_, err = provider.Provision(context.Background(), core.ProvisionRequest{SandboxID: "box", Revision: testRevision(t, "same"), Generation: 1})
			if tc.wantErr == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.wantErr)
				require.ErrorIs(t, err, ErrPermanent)
			}
		})
	}
}

func TestStatusClassification(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   error
	}{
		{http.StatusUnprocessableEntity, ErrPermanent},
		{http.StatusBadRequest, ErrPermanent},
		{http.StatusServiceUnavailable, ErrTransient},
		{http.StatusTooManyRequests, ErrTransient},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error":"classified"}`))
			}))
			defer server.Close()
			provider, err := NewProvider(server.URL, server.Client(), "host")
			require.NoError(t, err)
			_, err = provider.Provision(context.Background(), core.ProvisionRequest{SandboxID: "box", Revision: testRevision(t, "same"), Generation: 1})
			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestObserveRunAndHealthMapping(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   core.OperationStatus
	}{
		{"queued", core.OperationPending}, {"assigned", core.OperationRunning}, {"running", core.OperationRunning},
		{"done", core.OperationSucceeded}, {"failed", core.OperationFailed}, {"cancelled", core.OperationFailed},
	} {
		t.Run(tc.status, func(t *testing.T) {
			provider, op := providerForObservation(t, fmt.Sprintf(`{"id":"run","topology":"cf-box-g1","status":%q,"error":"boom"}`, tc.status), `{"status":"healthy"}`)
			got, err := provider.ObserveOperation(context.Background(), op)
			require.NoError(t, err)
			require.Equal(t, tc.want, got.Status)
			if tc.want == core.OperationFailed {
				require.NotEmpty(t, got.Error)
			}
		})
	}

	for _, tc := range []struct {
		status string
		want   core.HealthStatus
	}{
		{"healthy", core.HealthHealthy}, {"drifted", core.HealthUnhealthy}, {"unknown", core.HealthUnknown},
	} {
		t.Run("health-"+tc.status, func(t *testing.T) {
			provider, op := providerForObservation(t, `{"id":"run","topology":"cf-box-g1","status":"done"}`, fmt.Sprintf(`{"status":%q}`, tc.status))
			health, err := provider.Health(context.Background(), op.Handle)
			require.NoError(t, err)
			require.Equal(t, tc.want, health.Status)
		})
	}
}

func TestProtocolAndValidationFailures(t *testing.T) {
	provider, op := providerForObservation(t, `{`, `{"status":"healthy"}`)
	_, err := provider.ObserveOperation(context.Background(), op)
	require.ErrorIs(t, err, ErrProtocol)

	_, err = provider.Provision(context.Background(), core.ProvisionRequest{SandboxID: "bad/id", Revision: testRevision(t, "same"), Generation: 1})
	require.ErrorIs(t, err, ErrPermanent)
}

func TestMutationTransportFailureIsAmbiguous(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection reset")
	})}
	provider, err := NewProvider("http://sysbox.invalid", client, "host")
	require.NoError(t, err)
	op, err := provider.Provision(context.Background(), core.ProvisionRequest{SandboxID: "box", Revision: testRevision(t, "same"), Generation: 1})
	require.ErrorIs(t, err, core.ErrAmbiguousOperation)
	require.Equal(t, "cf-box-g1", op.InstanceKey)
	require.True(t, op.Handle.Valid())
}

func TestObserveAmbiguousApplyFindsOneScopedRun(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/runs", r.URL.Path)
		require.Equal(t, "cf-box-g1", r.URL.Query().Get("topology"))
		_, _ = w.Write([]byte(`{"runs":[{"id":"other","topology":"cf-other-g1","plan_id":"plan-1","agent_id":"host","status":"done"},{"id":"run-1","topology":"cf-box-g1","plan_id":"plan-1","agent_id":"host","status":"running"}]}`))
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", PlanID: "plan-1", AgentID: "host", Phase: "apply_ambiguous", Digest: "digest"})
	require.NoError(t, err)
	op, err := provider.ObserveOperation(context.Background(), core.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: core.OperationPending, Handle: handle})
	require.NoError(t, err)
	require.Equal(t, "run-1", op.ExternalID)
	require.Equal(t, core.OperationRunning, op.Status)
}

func TestPlanAmbiguityResolutionRequiresUniqueStableMatch(t *testing.T) {
	for _, tc := range []struct {
		name, plans string
		wantErr     error
	}{
		{"zero", `[]`, nil},
		{"one", `[{"id":"plan-1","revision":"abcdef123456","fingerprint":{"config_sha256":"abcdef1234567890"}}]`, nil},
		{"multiple", `[{"id":"plan-1","revision":"abcdef123456","fingerprint":{"config_sha256":"abcdef1234567890"}},{"id":"plan-2","revision":"abcdef123456","fingerprint":{"config_sha256":"abcdef1234567890"}}]`, core.ErrConflict},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				require.Equal(t, http.MethodGet, r.Method)
				_, _ = fmt.Fprintf(w, `{"plans":%s}`, tc.plans)
			}))
			defer server.Close()
			provider, err := NewProvider(server.URL, server.Client(), "")
			require.NoError(t, err)
			handle, _ := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "plan_ambiguous", Digest: "abcdef1234567890", Revision: "abcdef123456"})
			op, err := provider.ObserveOperation(context.Background(), core.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: core.OperationPending, Handle: handle})
			if tc.wantErr != nil {
				require.ErrorIs(t, err, tc.wantErr)
				return
			}
			require.NoError(t, err)
			var got providerHandle
			require.NoError(t, json.Unmarshal(op.Handle.RawMessage(), &got))
			if tc.name == "zero" {
				require.Equal(t, "plan", got.Phase)
				require.Empty(t, got.PlanID)
			} else {
				require.Equal(t, "apply", got.Phase)
				require.Equal(t, "plan-1", got.PlanID)
			}
		})
	}
}

func TestCreateAmbiguityRecovery(t *testing.T) {
	t.Run("absent becomes safe retry without same-call mutation", func(t *testing.T) {
		posts := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet {
				http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
				return
			}
			posts++
			_, _ = w.Write([]byte(`{"name":"cf-box-g1"}`))
		}))
		defer server.Close()
		provider, _ := NewProvider(server.URL, server.Client(), "")
		rev := testRevision(t, "same")
		handle, _ := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "create", Digest: rev.Digest, Revision: rev.Digest[:12]})
		op, err := provider.ObserveOperation(context.Background(), core.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: core.OperationPending, Handle: handle})
		require.NoError(t, err)
		require.Zero(t, posts)
		var got providerHandle
		require.NoError(t, json.Unmarshal(op.Handle.RawMessage(), &got))
		require.Equal(t, "create", got.Phase)

		op, err = provider.Provision(context.Background(), core.ProvisionRequest{SandboxID: "box", Revision: rev, Generation: 1})
		require.NoError(t, err)
		require.Equal(t, 1, posts)
		require.NoError(t, json.Unmarshal(op.Handle.RawMessage(), &got))
		require.Equal(t, "plan", got.Phase)
	})

	t.Run("matching HCL advances", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("same")) }))
		defer server.Close()
		provider, _ := NewProvider(server.URL, server.Client(), "")
		rev := testRevision(t, "same")
		handle, _ := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "create", Digest: rev.Digest, Revision: rev.Digest[:12]})
		op, err := provider.ObserveOperation(context.Background(), core.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: core.OperationPending, Handle: handle})
		require.NoError(t, err)
		var got providerHandle
		require.NoError(t, json.Unmarshal(op.Handle.RawMessage(), &got))
		require.Equal(t, "plan", got.Phase)
	})
}

func TestApplyMalformedMutationResponseResolvesFromRunList(t *testing.T) {
	step := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step++
		if step == 1 {
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{`))
			return
		}
		require.Equal(t, "/v1/runs", r.URL.Path)
		_, _ = w.Write([]byte(`{"runs":[{"id":"run-1","topology":"cf-box-g1","plan_id":"plan-1","status":"running"}]}`))
	}))
	defer server.Close()
	provider, _ := NewProvider(server.URL, server.Client(), "")
	handle, _ := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "apply", PlanID: "plan-1", Digest: "digest", Revision: "revision"})
	op := core.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: core.OperationPending, Handle: handle}
	op, err := provider.ObserveOperation(context.Background(), op)
	require.ErrorIs(t, err, core.ErrAmbiguousOperation)
	op, err = provider.ObserveOperation(context.Background(), op)
	require.NoError(t, err)
	require.Equal(t, "run-1", op.ExternalID)
	require.Equal(t, core.OperationRunning, op.Status)
}

func TestMutationDecodeFailureReturnsPersistableAmbiguousPhase(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/topologies":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"cf-box-g1"}`))
		case strings.HasSuffix(r.URL.Path, "/plans"):
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{`))
		}
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "")
	require.NoError(t, err)
	rev := testRevision(t, "same")
	op, err := provider.Provision(context.Background(), core.ProvisionRequest{SandboxID: "box", Revision: rev, Generation: 1})
	require.NoError(t, err)
	_, err = provider.ObserveOperation(context.Background(), op)
	require.ErrorIs(t, err, core.ErrAmbiguousOperation)
}

func TestCreateMutationReadFailureIsAmbiguous(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusCreated, Header: make(http.Header), Body: &trackingBody{Reader: failingReader{}}}, nil
	})}
	provider, err := NewProvider("http://sysbox.invalid", client, "")
	require.NoError(t, err)
	op, err := provider.Provision(context.Background(), core.ProvisionRequest{SandboxID: "box", Revision: testRevision(t, "same"), Generation: 1})
	require.ErrorIs(t, err, core.ErrAmbiguousOperation)
	require.True(t, op.Handle.Valid())
}

func TestClientClosesAndLimitsResponseBodies(t *testing.T) {
	for _, tc := range []struct {
		name string
		body []byte
		want error
	}{
		{name: "success", body: []byte(`{"id":"run","topology":"cf-box-g1","status":"done"}`)},
		{name: "oversize", body: bytes.Repeat([]byte("x"), maxResponseBytes+1), want: ErrProtocol},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := &trackingBody{Reader: bytes.NewReader(tc.body)}
			client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: http.StatusOK, Body: body, Header: make(http.Header)}, nil
			})}
			provider, err := NewProvider("http://sysbox.invalid", client, "host")
			require.NoError(t, err)
			handle, err := newHandle(providerHandle{Topology: "cf-box-g1", RunID: "run"})
			require.NoError(t, err)
			_, err = provider.ObserveOperation(context.Background(), core.ProviderOperation{ExternalID: "run", InstanceKey: "cf-box-g1", Status: core.OperationRunning, Handle: handle})
			if tc.want == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.want)
			}
			require.True(t, body.closed)
		})
	}
}

func providerForObservation(t *testing.T, run, health string) (*Provider, core.ProviderOperation) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/runs/") {
			_, _ = w.Write([]byte(run))
			return
		}
		_, _ = w.Write([]byte(health))
	}))
	t.Cleanup(server.Close)
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", RunID: "run"})
	require.NoError(t, err)
	return provider, core.ProviderOperation{ExternalID: "run", InstanceKey: "cf-box-g1", Status: core.OperationRunning, Handle: handle}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type trackingBody struct {
	io.Reader
	closed bool
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read timeout") }

func (b *trackingBody) Close() error {
	b.closed = true
	return nil
}

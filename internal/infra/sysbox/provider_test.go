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

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

func testRevision(t *testing.T, hcl string) scenario.ScenarioRevision {
	t.Helper()
	revision, err := scenario.NewScenarioRevision("scenario", "sysbox", "topology.hcl", []byte(hcl))
	require.NoError(t, err)
	return revision
}

func TestAuthenticatedProviderSendsControlPlaneIdentity(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "Bearer secret-token", r.Header.Get("Authorization"))
		require.Equal(t, "cyberfield", r.Header.Get("X-Sysbox-User"))
		require.Equal(t, "admin", r.Header.Get("X-Sysbox-Roles"))
		_, _ = w.Write([]byte(`{"name":"cf-box-g1"}`))
	}))
	defer server.Close()
	provider, err := NewAuthenticatedProvider(server.URL, server.Client(), "host", "secret-token")
	require.NoError(t, err)

	_, err = provider.Provision(context.Background(), sandbox.ProvisionRequest{SandboxID: "box", Revision: testRevision(t, "same"), Generation: 1})
	require.NoError(t, err)
}

func TestPrepareProvisionReturnsDeterministicIdentityWithoutCallingSysbox(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests++ }))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	revision := testRevision(t, "same")

	first, err := provider.PrepareProvision(sandbox.ProvisionRequest{SandboxID: "box", Revision: revision, Generation: 1})
	require.NoError(t, err)
	second, err := provider.PrepareProvision(sandbox.ProvisionRequest{SandboxID: "box", Revision: revision, Generation: 1})
	require.NoError(t, err)

	require.Equal(t, first, second)
	require.Equal(t, "provision:cf-box-g1", first.ExternalID)
	require.Equal(t, "cf-box-g1", first.InstanceKey)
	require.Zero(t, requests)
}

func TestPrepareDestroyReturnsDeterministicFullCleanupIdentityWithoutCallingSysbox(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { requests++ }))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "run", RunID: "apply-run", AgentID: "host"})
	require.NoError(t, err)

	first, err := provider.PrepareDestroy(sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: handle, Generation: 2})
	require.NoError(t, err)
	second, err := provider.PrepareDestroy(sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: handle, Generation: 2})
	require.NoError(t, err)

	require.Equal(t, first, second)
	require.Equal(t, "destroy:cf-box-g1:g2", first.ExternalID)
	require.Equal(t, sandbox.OperationPending, first.Status)
	prepared, err := decodeHandle(first.Handle)
	require.NoError(t, err)
	require.Equal(t, "destroy_prepared", prepared.Phase)
	require.Equal(t, first.ExternalID, prepared.OperationKey)
	require.Zero(t, requests)
}

func TestPrepareDestroyUsesDifferentIdentityForExplicitRetryGeneration(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("prepare destroy must not call Sysbox")
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "run", RunID: "apply-run", AgentID: "host"})
	require.NoError(t, err)

	first, err := provider.PrepareDestroy(sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: handle, Generation: 2})
	require.NoError(t, err)
	retry, err := provider.PrepareDestroy(sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: handle, Generation: 3})
	require.NoError(t, err)

	require.Equal(t, "destroy:cf-box-g1:g2", first.ExternalID)
	require.Equal(t, "destroy:cf-box-g1:g3", retry.ExternalID)
	require.NotEqual(t, first.ExternalID, retry.ExternalID)
}

func TestDestroyOperationKeyHashesValuesBeyondSysboxLimit(t *testing.T) {
	topology := strings.Repeat("a", 120)

	first := destroyOperationKey(topology, 42)
	second := destroyOperationKey(topology, 42)
	retry := destroyOperationKey(topology, 43)

	require.Equal(t, first, second)
	require.NotEqual(t, first, retry)
	require.LessOrEqual(t, len(first), 128)
	require.Regexp(t, `^destroy:[0-9a-f]{64}$`, first)
}

func TestPrepareDestroyPreservesMetadataOnlyCleanup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("prepare destroy must not call Sysbox")
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "plan", AgentID: "host"})
	require.NoError(t, err)

	op, err := provider.PrepareDestroy(sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: handle, Generation: 2})
	require.NoError(t, err)
	prepared, err := decodeHandle(op.Handle)
	require.NoError(t, err)
	require.Equal(t, "destroy_metadata_prepared", prepared.Phase)
}

func TestDestroyObservesRunBeforeDeletingTopologyMetadata(t *testing.T) {
	var paths []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.Method+" "+r.URL.Path)
		switch r.URL.Path {
		case "/v1/topologies/cf-box-g1/destroy":
			require.Equal(t, "destroy:cf-box-g1:g1", r.Header.Get("Idempotency-Key"))
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"run_id":"destroy-run"}`))
		case "/v1/runs/destroy-run":
			_, _ = w.Write([]byte(`{"id":"destroy-run","topology":"cf-box-g1","status":"done"}`))
		case "/v1/topologies/cf-box-g1":
			w.WriteHeader(http.StatusNoContent)
		case "/v1/topologies/cf-box-g1/hcl":
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "run", RunID: "provision-run"})
	require.NoError(t, err)
	op, err := provider.Destroy(context.Background(), sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: handle, Generation: 1})
	require.NoError(t, err)
	require.Equal(t, sandbox.OperationRunning, op.Status)
	op, err = provider.ObserveOperation(context.Background(), op)
	require.NoError(t, err)
	require.Equal(t, sandbox.OperationSucceeded, op.Status)
	require.Equal(t, []string{"POST /v1/topologies/cf-box-g1/destroy", "GET /v1/runs/destroy-run", "DELETE /v1/topologies/cf-box-g1", "GET /v1/topologies/cf-box-g1/hcl"}, paths)
}

func TestDestroyExplicitRetryUsesNewGenerationOperationKey(t *testing.T) {
	var operationKeys []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodPost, r.Method)
		require.Equal(t, "/v1/topologies/cf-box-g1/destroy", r.URL.Path)
		operationKeys = append(operationKeys, r.Header.Get("Idempotency-Key"))
		_, _ = fmt.Fprintf(w, `{"run_id":"run-%d"}`, len(operationKeys))
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	original, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "run", RunID: "apply-run", AgentID: "host"})
	require.NoError(t, err)
	first, err := provider.PrepareDestroy(sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: original, Generation: 2})
	require.NoError(t, err)
	retry, err := provider.PrepareDestroy(sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: original, Generation: 3})
	require.NoError(t, err)

	_, err = provider.Destroy(context.Background(), sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: first.Handle, Generation: 2})
	require.NoError(t, err)
	_, err = provider.Destroy(context.Background(), sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: retry.Handle, Generation: 3})
	require.NoError(t, err)

	require.Equal(t, []string{"destroy:cf-box-g1:g2", "destroy:cf-box-g1:g3"}, operationKeys)
}

func TestDestroyRunKeepsOperationNonTerminalUntilMetadataDeleteSucceeds(t *testing.T) {
	deleteCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs/destroy-run":
			_, _ = w.Write([]byte(`{"id":"destroy-run","topology":"cf-box-g1","status":"done"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/topologies/cf-box-g1":
			deleteCalls++
			if deleteCalls == 1 {
				http.Error(w, `{"error":"temporary"}`, http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/topologies/cf-box-g1/hcl":
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "destroy", RunID: "destroy-run"})
	require.NoError(t, err)
	op := sandbox.ProviderOperation{ExternalID: "destroy:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationRunning, Handle: handle}

	op, err = provider.ObserveOperation(context.Background(), op)
	require.Error(t, err)
	require.Equal(t, sandbox.OperationRunning, op.Status)
	op, err = provider.ObserveOperation(context.Background(), op)
	require.NoError(t, err)
	require.Equal(t, sandbox.OperationSucceeded, op.Status)
	require.Equal(t, 2, deleteCalls)
}

func TestDestroyDeletesPlanOnlyTopologyMetadataWithoutSchedulingRun(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		switch {
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/topologies/cf-box-g1":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"name":"cf-box-g1","message":"topology deleted"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/topologies/cf-box-g1/hcl":
			http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		default:
			t.Fatalf("unexpected full-capability operation %s %s", r.Method, r.URL.RequestURI())
		}
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host-without-runtime-capabilities")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "plan", Digest: "digest", Revision: "revision"})
	require.NoError(t, err)

	op, err := provider.Destroy(context.Background(), sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: handle, Generation: 2})

	require.NoError(t, err)
	require.Equal(t, sandbox.OperationSucceeded, op.Status)
	require.Equal(t, "destroy:cf-box-g1:g2", op.ExternalID)
	require.Equal(t, []string{
		"DELETE /v1/topologies/cf-box-g1",
		"GET /v1/topologies/cf-box-g1/hcl",
	}, requests)
}

func TestDestroyReconcilesApplyCrashWindowBeforeDeletingMetadata(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/topologies/cf-box-g1/destroy":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"run_id":"destroy-run"}`))
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "apply", PlanID: "plan-1", AgentID: "host"})
	require.NoError(t, err)

	op, err := provider.Destroy(context.Background(), sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: handle, Generation: 2})

	require.NoError(t, err)
	require.Equal(t, sandbox.OperationRunning, op.Status)
	require.Equal(t, []string{
		"POST /v1/topologies/cf-box-g1/destroy",
	}, requests)
}

func TestDestroyResponseLossReusesExistingRunWithoutSecondPost(t *testing.T) {
	postCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/topologies/cf-box-g1/destroy":
			postCount++
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs":
			_, _ = w.Write([]byte(`{"runs":[{"id":"destroy-run","topology":"cf-box-g1","op":"destroy","status":"running","agent_id":"host","operation_key":"destroy:cf-box-g1:g2"}]}`))
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "run", RunID: "provision-run", AgentID: "host"})
	require.NoError(t, err)

	op, err := provider.Destroy(context.Background(), sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: handle, Generation: 2})
	require.ErrorIs(t, err, sandbox.ErrAmbiguousOperation)
	require.NotEmpty(t, op.ExternalID)
	op, err = provider.ObserveOperation(context.Background(), op)
	require.NoError(t, err)
	require.Equal(t, sandbox.OperationRunning, op.Status)
	require.Equal(t, 1, postCount)
}

func TestAmbiguousDestroySucceededRunDeletesTopologyMetadata(t *testing.T) {
	var requests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs":
			_, _ = w.Write([]byte(`{"runs":[{"id":"destroy-run","topology":"cf-box-g1","op":"destroy","status":"done","agent_id":"host"}]}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/topologies/cf-box-g1":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/topologies/cf-box-g1/hcl":
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "destroy_ambiguous", AgentID: "host"})
	require.NoError(t, err)
	op := sandbox.ProviderOperation{ExternalID: "destroy:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle}

	op, err = provider.ObserveOperation(context.Background(), op)
	require.NoError(t, err)
	require.Equal(t, sandbox.OperationSucceeded, op.Status)
	require.Equal(t, []string{
		"GET /v1/runs?topology=cf-box-g1",
		"DELETE /v1/topologies/cf-box-g1",
		"GET /v1/topologies/cf-box-g1/hcl",
	}, requests)
}

func TestAmbiguousDestroyMatchesOnlyItsGenerationOperationKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs":
			_, _ = w.Write([]byte(`{"runs":[` +
				`{"id":"old-failed","topology":"cf-box-g1","op":"destroy","status":"failed","agent_id":"host","operation_key":"destroy:cf-box-g1:g2"},` +
				`{"id":"current-run","topology":"cf-box-g1","op":"destroy","status":"running","agent_id":"host","operation_key":"destroy:cf-box-g1:g3"}` +
				`]}`))
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "destroy_ambiguous", AgentID: "host", OperationKey: "destroy:cf-box-g1:g3"})
	require.NoError(t, err)
	op := sandbox.ProviderOperation{ExternalID: "destroy:cf-box-g1:g3", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle}

	op, err = provider.ObserveOperation(context.Background(), op)

	require.NoError(t, err)
	require.Equal(t, sandbox.OperationRunning, op.Status)
	resolved, decodeErr := decodeHandle(op.Handle)
	require.NoError(t, decodeErr)
	require.Equal(t, "current-run", resolved.RunID)
	require.Equal(t, "destroy:cf-box-g1:g3", resolved.OperationKey)
}

func TestObserveDestroyRejectsOperationKeyMismatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("mismatched durable identity must be rejected before calling Sysbox")
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "destroy_ambiguous", AgentID: "host", OperationKey: "destroy:cf-box-g1:g3"})
	require.NoError(t, err)
	op := sandbox.ProviderOperation{ExternalID: "destroy:cf-box-g1:g2", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle}

	_, err = provider.ObserveOperation(context.Background(), op)

	require.ErrorIs(t, err, ErrProtocol)
}

func TestAmbiguousDestroyKeepsOperationNonTerminalUntilMetadataVerificationSucceeds(t *testing.T) {
	verifyCalls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs":
			_, _ = w.Write([]byte(`{"runs":[{"id":"destroy-run","topology":"cf-box-g1","op":"destroy","status":"done","agent_id":"host"}]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs/destroy-run":
			_, _ = w.Write([]byte(`{"id":"destroy-run","topology":"cf-box-g1","op":"destroy","status":"done","agent_id":"host"}`))
		case r.Method == http.MethodDelete && r.URL.Path == "/v1/topologies/cf-box-g1":
			w.WriteHeader(http.StatusNoContent)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/topologies/cf-box-g1/hcl":
			verifyCalls++
			if verifyCalls == 1 {
				http.Error(w, `{"error":"temporary"}`, http.StatusInternalServerError)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "destroy_ambiguous", AgentID: "host"})
	require.NoError(t, err)
	op := sandbox.ProviderOperation{ExternalID: "destroy:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle}

	op, err = provider.ObserveOperation(context.Background(), op)
	require.Error(t, err)
	require.Equal(t, sandbox.OperationPending, op.Status)
	op, err = provider.ObserveOperation(context.Background(), op)
	require.NoError(t, err)
	require.Equal(t, sandbox.OperationSucceeded, op.Status)
	require.Equal(t, 2, verifyCalls)
}

func TestDestroyResponseLossRequiresTwoEmptyLookupsBeforeRetryingPost(t *testing.T) {
	postCount := 0
	lookupCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/topologies/cf-box-g1/destroy":
			postCount++
			w.WriteHeader(http.StatusAccepted)
			if postCount == 1 {
				_, _ = w.Write([]byte(`{`))
				return
			}
			_, _ = w.Write([]byte(`{"run_id":"destroy-run"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/v1/runs":
			lookupCount++
			_, _ = w.Write([]byte(`{"runs":[]}`))
		default:
			t.Fatalf("unexpected request %s %s", r.Method, r.URL.RequestURI())
		}
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "run", RunID: "provision-run", AgentID: "host"})
	require.NoError(t, err)

	op, err := provider.Destroy(context.Background(), sandbox.DestroyRequest{SandboxID: "box", ProviderHandle: handle, Generation: 2})
	require.ErrorIs(t, err, sandbox.ErrAmbiguousOperation)
	op, err = provider.ObserveOperation(context.Background(), op)
	require.ErrorIs(t, err, sandbox.ErrProviderTransient)
	require.Equal(t, 1, postCount, "one empty lookup cannot prove the original request was not still in flight")
	prepared, decodeErr := decodeHandle(op.Handle)
	require.NoError(t, decodeErr)
	require.Equal(t, "destroy_ambiguous_confirmed_absent", prepared.Phase)

	op, err = provider.ObserveOperation(context.Background(), op)
	require.NoError(t, err)
	require.Equal(t, sandbox.OperationRunning, op.Status)
	require.Equal(t, 2, postCount)
	require.Equal(t, 2, lookupCount)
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
			_, err = provider.Provision(context.Background(), sandbox.ProvisionRequest{SandboxID: "box", Revision: testRevision(t, "same"), Generation: 1})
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
		{http.StatusServiceUnavailable, sandbox.ErrAmbiguousOperation},
		{http.StatusTooManyRequests, sandbox.ErrAmbiguousOperation},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error":"classified"}`))
			}))
			defer server.Close()
			provider, err := NewProvider(server.URL, server.Client(), "host")
			require.NoError(t, err)
			_, err = provider.Provision(context.Background(), sandbox.ProvisionRequest{SandboxID: "box", Revision: testRevision(t, "same"), Generation: 1})
			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestObserveRunAndHealthMapping(t *testing.T) {
	for _, tc := range []struct {
		status string
		want   sandbox.OperationStatus
	}{
		{"queued", sandbox.OperationPending}, {"assigned", sandbox.OperationRunning}, {"running", sandbox.OperationRunning},
		{"done", sandbox.OperationSucceeded}, {"failed", sandbox.OperationFailed}, {"cancelled", sandbox.OperationFailed},
	} {
		t.Run(tc.status, func(t *testing.T) {
			provider, op := providerForObservation(t, fmt.Sprintf(`{"id":"run","topology":"cf-box-g1","status":%q,"error":"boom"}`, tc.status), `{"status":"healthy"}`)
			got, err := provider.ObserveOperation(context.Background(), op)
			require.NoError(t, err)
			require.Equal(t, tc.want, got.Status)
			if tc.want == sandbox.OperationFailed {
				require.NotEmpty(t, got.Error)
			}
		})
	}

	for _, tc := range []struct {
		status string
		want   sandbox.HealthStatus
	}{
		{"healthy", sandbox.HealthHealthy}, {"drifted", sandbox.HealthUnhealthy}, {"unknown", sandbox.HealthUnknown},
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

	_, err = provider.Provision(context.Background(), sandbox.ProvisionRequest{SandboxID: "bad/id", Revision: testRevision(t, "same"), Generation: 1})
	require.ErrorIs(t, err, ErrPermanent)
}

func TestMutationTransportFailureIsAmbiguous(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("connection reset")
	})}
	provider, err := NewProvider("http://sysbox.invalid", client, "host")
	require.NoError(t, err)
	op, err := provider.Provision(context.Background(), sandbox.ProvisionRequest{SandboxID: "box", Revision: testRevision(t, "same"), Generation: 1})
	require.ErrorIs(t, err, sandbox.ErrAmbiguousOperation)
	require.Equal(t, "cf-box-g1", op.InstanceKey)
	require.True(t, op.Handle.Valid())
}

func TestObserveAmbiguousCreateReportsConfirmedAbsence(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, http.MethodGet, r.Method)
		require.Equal(t, "/v1/topologies/cf-box-g1/hcl", r.URL.Path)
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "create", Digest: "digest", Revision: "revision", AgentID: "host"})
	require.NoError(t, err)
	op := sandbox.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle}

	got, err := provider.ObserveOperation(context.Background(), op)
	require.ErrorIs(t, err, sandbox.ErrProviderOperationNotFound)
	require.Equal(t, op.ExternalID, got.ExternalID)
	require.Equal(t, op.InstanceKey, got.InstanceKey)
}

func TestObservePlanReportsConfirmedTopologyAbsenceBeforeMutation(t *testing.T) {
	posts := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/v1/topologies/cf-box-g1/hcl" {
			http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
			return
		}
		posts++
		_, _ = w.Write([]byte(`{"id":"plan-1"}`))
	}))
	defer server.Close()
	provider, err := NewProvider(server.URL, server.Client(), "host")
	require.NoError(t, err)
	handle, err := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "plan", Digest: "digest", Revision: "revision", AgentID: "host"})
	require.NoError(t, err)
	op := sandbox.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle}

	got, err := provider.ObserveOperation(context.Background(), op)

	require.ErrorIs(t, err, sandbox.ErrProviderOperationNotFound)
	require.Equal(t, op.ExternalID, got.ExternalID)
	require.Zero(t, posts)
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
	op, err := provider.ObserveOperation(context.Background(), sandbox.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle})
	require.NoError(t, err)
	require.Equal(t, "provision:cf-box-g1", op.ExternalID)
	require.Equal(t, sandbox.OperationRunning, op.Status)
}

func TestPlanAmbiguityResolutionRequiresUniqueStableMatch(t *testing.T) {
	for _, tc := range []struct {
		name, plans string
		wantErr     error
	}{
		{"zero", `[]`, nil},
		{"one", `[{"id":"plan-1","revision":"abcdef123456","fingerprint":{"config_sha256":"abcdef1234567890"}}]`, nil},
		{"multiple", `[{"id":"plan-1","revision":"abcdef123456","fingerprint":{"config_sha256":"abcdef1234567890"}},{"id":"plan-2","revision":"abcdef123456","fingerprint":{"config_sha256":"abcdef1234567890"}}]`, sandbox.ErrConflict},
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
			op, err := provider.ObserveOperation(context.Background(), sandbox.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle})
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
		op, err := provider.ObserveOperation(context.Background(), sandbox.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle})
		require.ErrorIs(t, err, sandbox.ErrProviderOperationNotFound)
		require.Zero(t, posts)
		var got providerHandle
		require.NoError(t, json.Unmarshal(op.Handle.RawMessage(), &got))
		require.Equal(t, "create", got.Phase)

		op, err = provider.Provision(context.Background(), sandbox.ProvisionRequest{SandboxID: "box", Revision: rev, Generation: 1})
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
		op, err := provider.ObserveOperation(context.Background(), sandbox.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle})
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
	op := sandbox.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle}
	op, err := provider.ObserveOperation(context.Background(), op)
	require.ErrorIs(t, err, sandbox.ErrAmbiguousOperation)
	op, err = provider.ObserveOperation(context.Background(), op)
	require.NoError(t, err)
	require.Equal(t, "provision:cf-box-g1", op.ExternalID)
	require.Equal(t, sandbox.OperationRunning, op.Status)
}

func TestProviderOperationIdentityStaysStableAcrossSandboxLifecycle(t *testing.T) {
	rev := testRevision(t, "same")
	step := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		step++
		switch step {
		case 1:
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"name":"cf-box-g1"}`))
		case 2:
			_, _ = w.Write([]byte("same"))
		case 3:
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"id":"plan-1","revision":%q,"fingerprint":{"config_sha256":%q}}`, rev.Digest[:12], rev.Digest)
		case 4:
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"run_id":"run-1","agent_id":"host"}`))
		case 5:
			_, _ = w.Write([]byte(`{"id":"run-1","topology":"cf-box-g1","plan_id":"plan-1","agent_id":"host","status":"done"}`))
		case 6:
			_, _ = w.Write([]byte(`{"status":"healthy"}`))
		}
	}))
	defer server.Close()
	provider, _ := NewProvider(server.URL, server.Client(), "host")
	box, err := sandbox.NewSandbox("box", rev.ID, "sysbox")
	require.NoError(t, err)
	require.NoError(t, box.MarkProvisioning())
	op, err := provider.Provision(context.Background(), sandbox.ProvisionRequest{SandboxID: "box", Revision: rev, Generation: 1})
	require.NoError(t, err)
	require.NoError(t, box.MarkProviderRun(op))
	for i := 0; i < 3; i++ {
		op, err = provider.ObserveOperation(context.Background(), op)
		require.NoError(t, err)
		require.Equal(t, "provision:cf-box-g1", op.ExternalID)
		require.NoError(t, box.MarkProviderRun(op))
	}
	health, err := provider.Health(context.Background(), op.Handle)
	require.NoError(t, err)
	require.NoError(t, box.MarkInitializing(health, box.Generation()))
	require.NoError(t, box.MarkVerifying(box.Generation()))
	require.NoError(t, box.MarkReady(health, box.Generation()))
}

func TestApplyAndRunIdentityValidation(t *testing.T) {
	t.Run("apply agent mismatch", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"run_id":"run","agent_id":"other"}`))
		}))
		defer server.Close()
		provider, _ := NewProvider(server.URL, server.Client(), "host")
		handle, _ := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "apply", PlanID: "plan", AgentID: "host"})
		_, err := provider.ObserveOperation(context.Background(), sandbox.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle})
		require.ErrorIs(t, err, ErrProtocol)
	})

	t.Run("empty configured agent binds selected agent", func(t *testing.T) {
		step := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			step++
			if step == 1 {
				w.WriteHeader(http.StatusAccepted)
				_, _ = w.Write([]byte(`{"run_id":"run","agent_id":"selected"}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":"run","topology":"cf-box-g1","plan_id":"plan","agent_id":"selected","status":"running"}`))
		}))
		defer server.Close()
		provider, _ := NewProvider(server.URL, server.Client(), "")
		handle, _ := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "apply", PlanID: "plan"})
		op, err := provider.ObserveOperation(context.Background(), sandbox.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle})
		require.NoError(t, err)
		var bound providerHandle
		require.NoError(t, json.Unmarshal(op.Handle.RawMessage(), &bound))
		require.Equal(t, "selected", bound.AgentID)
		_, err = provider.ObserveOperation(context.Background(), op)
		require.NoError(t, err)
	})

	for _, tc := range []struct{ name, plan, agent string }{
		{"run plan mismatch", "other", "host"}, {"run agent mismatch", "plan", "other"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider, op := providerForObservation(t, fmt.Sprintf(`{"id":"run","topology":"cf-box-g1","plan_id":%q,"agent_id":%q,"status":"running"}`, tc.plan, tc.agent), `{"status":"healthy"}`)
			handle, _ := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "run", RunID: "run", PlanID: "plan", AgentID: "host"})
			op.Handle, op.ExternalID = handle, "provision:cf-box-g1"
			_, err := provider.ObserveOperation(context.Background(), op)
			require.ErrorIs(t, err, ErrProtocol)
		})
	}
}

func TestMutationServerErrorRecoversByPhaseObservation(t *testing.T) {
	t.Run("plan committed before 500", func(t *testing.T) {
		posts := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/hcl") {
				_, _ = w.Write([]byte("topology"))
				return
			}
			if r.Method == http.MethodPost {
				posts++
				http.Error(w, "late failure", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write([]byte(`{"plans":[{"id":"plan","revision":"revision","fingerprint":{"config_sha256":"digest"}}]}`))
		}))
		defer server.Close()
		provider, _ := NewProvider(server.URL, server.Client(), "")
		handle, _ := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "plan", Digest: "digest", Revision: "revision"})
		op := sandbox.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle}
		op, err := provider.ObserveOperation(context.Background(), op)
		require.ErrorIs(t, err, sandbox.ErrAmbiguousOperation)
		require.Equal(t, 1, posts)
		op, err = provider.ObserveOperation(context.Background(), op)
		require.NoError(t, err)
		var got providerHandle
		require.NoError(t, json.Unmarshal(op.Handle.RawMessage(), &got))
		require.Equal(t, "apply", got.Phase)
	})

	t.Run("apply committed before 503", func(t *testing.T) {
		step := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			step++
			if step == 1 {
				http.Error(w, "late failure", http.StatusServiceUnavailable)
				return
			}
			_, _ = w.Write([]byte(`{"runs":[{"id":"run","topology":"cf-box-g1","plan_id":"plan","status":"running"}]}`))
		}))
		defer server.Close()
		provider, _ := NewProvider(server.URL, server.Client(), "")
		handle, _ := newHandle(providerHandle{Topology: "cf-box-g1", Phase: "apply", PlanID: "plan"})
		op := sandbox.ProviderOperation{ExternalID: "provision:cf-box-g1", InstanceKey: "cf-box-g1", Status: sandbox.OperationPending, Handle: handle}
		op, err := provider.ObserveOperation(context.Background(), op)
		require.ErrorIs(t, err, sandbox.ErrAmbiguousOperation)
		op, err = provider.ObserveOperation(context.Background(), op)
		require.NoError(t, err)
		require.Equal(t, sandbox.OperationRunning, op.Status)
	})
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
	op, err := provider.Provision(context.Background(), sandbox.ProvisionRequest{SandboxID: "box", Revision: rev, Generation: 1})
	require.NoError(t, err)
	_, err = provider.ObserveOperation(context.Background(), op)
	require.ErrorIs(t, err, sandbox.ErrAmbiguousOperation)
}

func TestCreateMutationReadFailureIsAmbiguous(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusCreated, Header: make(http.Header), Body: &trackingBody{Reader: failingReader{}}}, nil
	})}
	provider, err := NewProvider("http://sysbox.invalid", client, "")
	require.NoError(t, err)
	op, err := provider.Provision(context.Background(), sandbox.ProvisionRequest{SandboxID: "box", Revision: testRevision(t, "same"), Generation: 1})
	require.ErrorIs(t, err, sandbox.ErrAmbiguousOperation)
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
			_, err = provider.ObserveOperation(context.Background(), sandbox.ProviderOperation{ExternalID: "run", InstanceKey: "cf-box-g1", Status: sandbox.OperationRunning, Handle: handle})
			if tc.want == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tc.want)
			}
			require.True(t, body.closed)
		})
	}
}

func providerForObservation(t *testing.T, run, health string) (*Provider, sandbox.ProviderOperation) {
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
	return provider, sandbox.ProviderOperation{ExternalID: "run", InstanceKey: "cf-box-g1", Status: sandbox.OperationRunning, Handle: handle}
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

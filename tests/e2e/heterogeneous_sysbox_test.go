package e2e_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sysboxadapter "github.com/pku-asal/cyberfield/internal/infra/sysbox"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

func TestHeterogeneousSysboxPublicAPILifecycle(t *testing.T) {
	if os.Getenv("CYBERFIELD_HETEROGENEOUS_E2E") != "1" {
		t.Skip("set CYBERFIELD_HETEROGENEOUS_E2E=1 for the privileged Sysbox gate")
	}
	baseURL := os.Getenv("CYBERFIELD_SYSBOX_HEALTH_URL")
	token := os.Getenv("CYBERFIELD_SYSBOX_TOKEN")
	agentID := os.Getenv("CYBERFIELD_SYSBOX_AGENT_ID")
	require.NotEmpty(t, baseURL)
	require.NotEmpty(t, token)
	require.NotEmpty(t, agentID)
	client := &http.Client{Timeout: 30 * time.Second}
	provider, err := sysboxadapter.NewAuthenticatedProvider(baseURL, client, agentID, token)
	require.NoError(t, err)
	executor, err := sysboxadapter.NewGuestExecutor(baseURL, client, token, 500*time.Millisecond, 1200)
	require.NoError(t, err)
	addresses, err := sysboxadapter.NewNodeAddressResolver(baseURL, client, token)
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join("..", "..", "assets", "scenarios", "test-mixed", "topology.hcl"))
	require.NoError(t, err)
	revision, err := scenario.NewScenarioRevision("heterogeneous-smoke", "sysbox", "topology.hcl", raw)
	require.NoError(t, err)
	rendered, err := scenario.RenderInstanceRevision(revision, netip.MustParsePrefix("10.253.253.0/24"))
	require.NoError(t, err)
	sandboxID := fmt.Sprintf("heterogeneous-smoke-%d", time.Now().UnixNano())
	request := sandbox.ProvisionRequest{SandboxID: sandboxID, Revision: rendered, Generation: 1}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	operation, err := provider.Provision(ctx, request)
	require.NoError(t, err)
	cleaned := false
	t.Cleanup(func() {
		if cleaned || !operation.Handle.Valid() {
			return
		}
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cleanupCancel()
		_ = destroyHeterogeneousTopology(cleanupCtx, provider, sandboxID, operation)
	})
	operation = waitProviderOperation(t, ctx, provider, operation)
	require.Equal(t, sandbox.OperationSucceeded, operation.Status)
	waitProviderHealthy(t, ctx, provider, operation.Handle, client, baseURL, token, operation.InstanceKey)

	for _, target := range []struct{ substrate, node string }{{"docker", "edge"}, {"firecracker", "worker"}, {"libvirt", "legacy"}} {
		t.Run(target.substrate, func(t *testing.T) {
			address, err := addresses.ResolveNodeAddress(ctx, operation.InstanceKey, target.node)
			require.NoError(t, err)
			require.NotEmpty(t, address)
			result, err := executor.Exec(ctx, operation.InstanceKey, target.node, initialization.GuestExecutionRequest{Argv: []string{"/bin/sh", "-c", "printf cyberfield-smoke"}, TimeoutSeconds: 30})
			require.NoError(t, err)
			require.Equal(t, 0, result.ExitCode, "stderr: %s", string(result.Stderr))
			require.Equal(t, "cyberfield-smoke", string(result.Stdout))
			path := "/tmp/cyberfield-smoke-" + target.substrate
			require.NoError(t, executor.PutFile(ctx, operation.InstanceKey, target.node, path, 0o600, []byte(target.substrate)))
			result, err = executor.Exec(ctx, operation.InstanceKey, target.node, initialization.GuestExecutionRequest{Argv: []string{"/bin/sh", "-c", "test -f '" + path + "'"}, TimeoutSeconds: 30})
			require.NoError(t, err)
			require.Equal(t, 0, result.ExitCode)
		})
	}

	require.NoError(t, destroyHeterogeneousTopology(ctx, provider, sandboxID, operation))
	cleaned = true
}

func waitProviderHealthy(t *testing.T, ctx context.Context, provider *sysboxadapter.Provider, handle sandbox.ProviderHandle, client *http.Client, baseURL, token, topology string) {
	t.Helper()
	var last sandbox.HealthObservation
	deadline := time.Now().Add(45 * time.Second)
	for time.Now().Before(deadline) {
		observed, err := provider.Health(ctx, handle)
		if err == nil && observed.Status == sandbox.HealthHealthy {
			return
		}
		if err == nil {
			last = observed
		}
		select {
		case <-ctx.Done():
			require.NoError(t, ctx.Err())
		case <-time.After(time.Second):
		}
	}
	require.FailNow(t, "Sysbox health did not converge", "last observation: %+v; resources: %s", last, readTopologyHealth(t, ctx, client, baseURL, token, topology))
}

func readTopologyHealth(t *testing.T, ctx context.Context, client *http.Client, baseURL, token, topology string) string {
	t.Helper()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(baseURL, "/")+"/v1/topologies/"+topology+"/health", nil)
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer "+token)
	response, err := client.Do(request)
	require.NoError(t, err)
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	require.NoError(t, err)
	return strings.TrimSpace(string(raw))
}

func waitProviderOperation(t *testing.T, ctx context.Context, provider *sysboxadapter.Provider, operation sandbox.ProviderOperation) sandbox.ProviderOperation {
	t.Helper()
	for operation.Status == sandbox.OperationPending || operation.Status == sandbox.OperationRunning {
		observed, err := provider.ObserveOperation(ctx, operation)
		if err != nil && !errors.Is(err, sandbox.ErrProviderTransient) && !errors.Is(err, sandbox.ErrAmbiguousOperation) {
			require.NoError(t, err)
		}
		if observed.ExternalID != "" {
			operation = observed
		}
		if operation.Status == sandbox.OperationSucceeded || operation.Status == sandbox.OperationFailed {
			break
		}
		select {
		case <-ctx.Done():
			require.NoError(t, ctx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
	if operation.Status == sandbox.OperationFailed {
		require.FailNow(t, "Sysbox operation failed", strings.TrimSpace(operation.Error))
	}
	return operation
}

func destroyHeterogeneousTopology(ctx context.Context, provider *sysboxadapter.Provider, sandboxID string, operation sandbox.ProviderOperation) error {
	prepared, err := provider.PrepareDestroy(sandbox.DestroyRequest{SandboxID: sandboxID, ProviderHandle: operation.Handle, Generation: 1})
	if err != nil {
		return err
	}
	destroyed, err := provider.Destroy(ctx, sandbox.DestroyRequest{SandboxID: sandboxID, ProviderHandle: prepared.Handle, Generation: 1})
	if err != nil && !errors.Is(err, sandbox.ErrAmbiguousOperation) {
		return err
	}
	if destroyed.ExternalID != "" {
		prepared = destroyed
	}
	for prepared.Status == sandbox.OperationPending || prepared.Status == sandbox.OperationRunning {
		observed, observeErr := provider.ObserveOperation(ctx, prepared)
		if observed.ExternalID != "" {
			prepared = observed
		}
		if observeErr != nil && !errors.Is(observeErr, sandbox.ErrProviderTransient) && !errors.Is(observeErr, sandbox.ErrAmbiguousOperation) {
			return observeErr
		}
		if prepared.Status == sandbox.OperationSucceeded {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	if prepared.Status != sandbox.OperationSucceeded {
		return errors.New("Sysbox destroy did not succeed")
	}
	return nil
}

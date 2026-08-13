package core

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSandboxProvisionLifecycle(t *testing.T) {
	box, err := NewSandbox("box-a", "campus-easy-rev", "sysbox")
	require.NoError(t, err)
	handle, err := NewProviderHandle([]byte(`{"topology_id":"topology-1"}`))
	require.NoError(t, err)

	require.Equal(t, SandboxPending, box.State)
	require.Equal(t, int64(0), box.Version)
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, box.MarkProviderRun(ProviderOperation{
		ExternalID: "run-1",
		Status:     OperationSucceeded,
		Handle:     handle,
	}))
	require.NoError(t, box.MarkReady())

	require.Equal(t, SandboxReady, box.State)
	require.Equal(t, int64(3), box.Version)
	require.Equal(t, "run-1", box.ProviderOperation.ExternalID)
	require.Equal(t, OperationSucceeded, box.ProviderOperation.Status)
	require.JSONEq(t, `{"topology_id":"topology-1"}`, string(box.ProviderHandle.RawMessage()))
}

func TestSandboxRejectsInvalidTransitions(t *testing.T) {
	t.Run("pending cannot become ready", func(t *testing.T) {
		box := newTestSandbox(t)
		require.ErrorIs(t, box.MarkReady(), ErrInvalidTransition)
		require.Equal(t, SandboxPending, box.State)
		require.Equal(t, int64(0), box.Version)
	})

	t.Run("provider run requires provisioning", func(t *testing.T) {
		box := newTestSandbox(t)
		err := box.MarkProviderRun(ProviderOperation{ExternalID: "run-1", Status: OperationRunning})
		require.ErrorIs(t, err, ErrInvalidTransition)
		require.Equal(t, int64(0), box.Version)
	})

	t.Run("ready cannot return to provisioning", func(t *testing.T) {
		box := newTestSandbox(t)
		require.NoError(t, box.MarkProvisioning())
		require.NoError(t, box.MarkProviderRun(successfulOperation(t)))
		require.NoError(t, box.MarkReady())
		require.ErrorIs(t, box.MarkProvisioning(), ErrInvalidTransition)
		require.Equal(t, SandboxReady, box.State)
		require.Equal(t, int64(3), box.Version)
	})
}

func TestSandboxReadyRequiresSuccessfulOperationAndHandle(t *testing.T) {
	tests := []struct {
		name      string
		operation ProviderOperation
	}{
		{name: "missing operation"},
		{name: "operation pending", operation: providerOperation(t, "run-1", OperationPending)},
		{name: "operation running", operation: providerOperation(t, "run-1", OperationRunning)},
		{name: "operation failed", operation: providerOperation(t, "run-1", OperationFailed)},
		{name: "missing handle", operation: ProviderOperation{ExternalID: "run-1", Status: OperationSucceeded}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			box := newTestSandbox(t)
			require.NoError(t, box.MarkProvisioning())
			if tt.operation.ExternalID != "" {
				require.NoError(t, box.MarkProviderRun(tt.operation))
			}

			require.Error(t, box.MarkReady())
			require.Equal(t, SandboxProvisioning, box.State)
		})
	}
}

func TestMarkProviderRunValidatesIdentityAndMonotonicStatus(t *testing.T) {
	box := newTestSandbox(t)
	require.NoError(t, box.MarkProvisioning())

	require.Error(t, box.MarkProviderRun(ProviderOperation{Status: OperationPending}))
	require.Error(t, box.MarkProviderRun(ProviderOperation{ExternalID: "run-1", Status: OperationStatus("invented")}))
	require.NoError(t, box.MarkProviderRun(providerOperation(t, "run-1", OperationPending)))
	require.NoError(t, box.MarkProviderRun(providerOperation(t, "run-1", OperationRunning)))
	require.Error(t, box.MarkProviderRun(providerOperation(t, "run-2", OperationSucceeded)))
	require.Error(t, box.MarkProviderRun(providerOperation(t, "run-1", OperationPending)))
	require.NoError(t, box.MarkProviderRun(providerOperation(t, "run-1", OperationSucceeded)))
	require.Error(t, box.MarkProviderRun(providerOperation(t, "run-1", OperationRunning)))
	require.Error(t, box.MarkProviderRun(providerOperation(t, "run-1", OperationFailed)))
}

func TestProviderHandleCopiesRawJSON(t *testing.T) {
	raw := []byte(`{"topology_id":"topology-1"}`)
	handle, err := NewProviderHandle(raw)
	require.NoError(t, err)
	raw[0] = 'X'
	require.JSONEq(t, `{"topology_id":"topology-1"}`, string(handle.RawMessage()))

	returned := handle.RawMessage()
	returned[0] = 'Y'
	require.JSONEq(t, `{"topology_id":"topology-1"}`, string(handle.RawMessage()))

	_, err = NewProviderHandle(nil)
	require.Error(t, err)
	_, err = NewProviderHandle([]byte("not-json"))
	require.Error(t, err)
}

func TestNewSandboxRejectsMissingIdentity(t *testing.T) {
	tests := []struct {
		name, id, revisionID, provider string
	}{
		{name: "id", revisionID: "rev-a", provider: "sysbox"},
		{name: "revision", id: "box-a", provider: "sysbox"},
		{name: "provider", id: "box-a", revisionID: "rev-a"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewSandbox(tt.id, tt.revisionID, tt.provider)
			require.Error(t, err)
		})
	}
}

func TestSandboxQuarantineFromAllowedStates(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*Sandbox)
		want  int64
	}{
		{name: "pending", setup: func(*Sandbox) {}, want: 1},
		{name: "provisioning", setup: func(box *Sandbox) {
			require.NoError(t, box.MarkProvisioning())
		}, want: 2},
		{name: "ready", setup: func(box *Sandbox) {
			require.NoError(t, box.MarkProvisioning())
			require.NoError(t, box.MarkProviderRun(successfulOperation(t)))
			require.NoError(t, box.MarkReady())
		}, want: 4},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			box := newTestSandbox(t)
			tt.setup(&box)

			require.NoError(t, box.Quarantine("health check failed"))
			require.Equal(t, SandboxQuarantined, box.State)
			require.Equal(t, "health check failed", box.QuarantineReason)
			require.Equal(t, tt.want, box.Version)
		})
	}
}

func TestSandboxQuarantineRequiresReason(t *testing.T) {
	box := newTestSandbox(t)

	err := box.Quarantine("")

	require.ErrorIs(t, err, ErrQuarantineReasonRequired)
	require.Equal(t, SandboxPending, box.State)
	require.Equal(t, int64(0), box.Version)
}

func TestSandboxCannotTransitionAfterQuarantine(t *testing.T) {
	box := newTestSandbox(t)
	require.NoError(t, box.Quarantine("invalid provider configuration"))

	require.ErrorIs(t, box.MarkProvisioning(), ErrInvalidTransition)
	require.ErrorIs(t, box.MarkReady(), ErrInvalidTransition)
	require.ErrorIs(t, box.Quarantine("another reason"), ErrInvalidTransition)
	require.Equal(t, int64(1), box.Version)
}

func newTestSandbox(t *testing.T) Sandbox {
	t.Helper()
	box, err := NewSandbox("box-a", "rev-a", "sysbox")
	require.NoError(t, err)
	return box
}

func providerOperation(t *testing.T, externalID string, status OperationStatus) ProviderOperation {
	t.Helper()
	handle, err := NewProviderHandle([]byte(`{"topology_id":"topology-1"}`))
	require.NoError(t, err)
	return ProviderOperation{ExternalID: externalID, Status: status, Handle: handle}
}

func successfulOperation(t *testing.T) ProviderOperation {
	t.Helper()
	return providerOperation(t, "run-1", OperationSucceeded)
}

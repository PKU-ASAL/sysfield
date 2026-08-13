package core

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSandboxProvisionLifecycle(t *testing.T) {
	box := NewSandbox("box-a", "campus-easy-rev", "sysbox")

	require.Equal(t, SandboxPending, box.State)
	require.Equal(t, int64(0), box.Version)
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, box.MarkProviderRun(ProviderOperation{
		ExternalID: "run-1",
		Status:     OperationRunning,
	}))
	require.NoError(t, box.MarkReady())

	require.Equal(t, SandboxReady, box.State)
	require.Equal(t, int64(3), box.Version)
	require.Equal(t, "run-1", box.ProviderOperation.ExternalID)
	require.Equal(t, OperationRunning, box.ProviderOperation.Status)
}

func TestSandboxRejectsInvalidTransitions(t *testing.T) {
	t.Run("pending cannot become ready", func(t *testing.T) {
		box := NewSandbox("box-a", "rev-a", "sysbox")
		require.ErrorIs(t, box.MarkReady(), ErrInvalidTransition)
		require.Equal(t, SandboxPending, box.State)
		require.Equal(t, int64(0), box.Version)
	})

	t.Run("provider run requires provisioning", func(t *testing.T) {
		box := NewSandbox("box-a", "rev-a", "sysbox")
		err := box.MarkProviderRun(ProviderOperation{ExternalID: "run-1", Status: OperationRunning})
		require.ErrorIs(t, err, ErrInvalidTransition)
		require.Equal(t, int64(0), box.Version)
	})

	t.Run("ready cannot return to provisioning", func(t *testing.T) {
		box := NewSandbox("box-a", "rev-a", "sysbox")
		require.NoError(t, box.MarkProvisioning())
		require.NoError(t, box.MarkReady())
		require.ErrorIs(t, box.MarkProvisioning(), ErrInvalidTransition)
		require.Equal(t, SandboxReady, box.State)
		require.Equal(t, int64(2), box.Version)
	})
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
			require.NoError(t, box.MarkReady())
		}, want: 3},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			box := NewSandbox("box-a", "rev-a", "sysbox")
			tt.setup(&box)

			require.NoError(t, box.Quarantine("health check failed"))
			require.Equal(t, SandboxQuarantined, box.State)
			require.Equal(t, "health check failed", box.QuarantineReason)
			require.Equal(t, tt.want, box.Version)
		})
	}
}

func TestSandboxQuarantineRequiresReason(t *testing.T) {
	box := NewSandbox("box-a", "rev-a", "sysbox")

	err := box.Quarantine("")

	require.ErrorIs(t, err, ErrQuarantineReasonRequired)
	require.Equal(t, SandboxPending, box.State)
	require.Equal(t, int64(0), box.Version)
}

func TestSandboxCannotTransitionAfterQuarantine(t *testing.T) {
	box := NewSandbox("box-a", "rev-a", "sysbox")
	require.NoError(t, box.Quarantine("invalid provider configuration"))

	require.ErrorIs(t, box.MarkProvisioning(), ErrInvalidTransition)
	require.ErrorIs(t, box.MarkReady(), ErrInvalidTransition)
	require.ErrorIs(t, box.Quarantine("another reason"), ErrInvalidTransition)
	require.Equal(t, int64(1), box.Version)
}

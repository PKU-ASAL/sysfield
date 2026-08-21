package sandbox

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSandboxProvisionLifecycle(t *testing.T) {
	box, err := NewSandbox("box-a", "campus-easy-rev", "sysbox")
	require.NoError(t, err)
	handle, err := NewProviderHandle([]byte(`{"topology_id":"topology-1"}`))
	require.NoError(t, err)

	require.Equal(t, SandboxPending, box.State())
	require.Equal(t, int64(0), box.Version())
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, box.MarkProviderRun(ProviderOperation{
		ExternalID: "run-1",
		Status:     OperationSucceeded,
		Handle:     handle,
	}))
	require.NoError(t, box.MarkInitializing(HealthObservation{Status: HealthHealthy}, 1))
	require.NoError(t, box.MarkVerifying(1))
	require.NoError(t, box.MarkReady(HealthObservation{Status: HealthHealthy}, 1))

	require.Equal(t, SandboxReady, box.State())
	require.Equal(t, int64(5), box.Version())
	require.Equal(t, "run-1", box.ProviderOperation().ExternalID)
	require.Equal(t, OperationSucceeded, box.ProviderOperation().Status)
	require.JSONEq(t, `{"topology_id":"topology-1"}`, string(box.ProviderHandle().RawMessage()))
}

func TestSandboxInitializingRequiresHealthyObservation(t *testing.T) {
	for _, status := range []HealthStatus{"", HealthUnknown, HealthUnhealthy} {
		box := newTestSandbox(t)
		require.NoError(t, box.MarkProvisioning())
		require.NoError(t, box.MarkProviderRun(successfulOperation(t)))
		require.Error(t, box.MarkInitializing(HealthObservation{Status: status}, 1))
		require.Equal(t, SandboxProvisioning, box.State())
	}
}

func TestRehydrateSandboxValidatesSnapshot(t *testing.T) {
	valid := SandboxSnapshot{ID: "box-a", RevisionID: "rev-a", Provider: "sysbox", Generation: 1, State: SandboxPending, Version: 0, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	box, err := RehydrateSandbox(valid)
	require.NoError(t, err)
	require.Equal(t, valid, box.Snapshot())

	invalid := valid
	invalid.State = SandboxReady
	_, err = RehydrateSandbox(invalid)
	require.Error(t, err)
	invalid = valid
	invalid.Version = -1
	_, err = RehydrateSandbox(invalid)
	require.Error(t, err)
}

func TestRehydrateSandboxRejectsInconsistentProviderHandles(t *testing.T) {
	now := time.Now()
	operation := successfulOperation(t)
	differentHandle, err := NewProviderHandle([]byte(`{"topology_id":"topology-2"}`))
	require.NoError(t, err)

	_, err = RehydrateSandbox(SandboxSnapshot{
		ID: "box-a", RevisionID: "rev-a", Provider: "sysbox", Generation: 1,
		State: SandboxProvisioning, Version: 2, CreatedAt: now, UpdatedAt: now,
		ProviderOperation: operation, ProviderHandle: differentHandle,
	})
	require.ErrorIs(t, err, ErrInvalidSandbox)

	_, err = RehydrateSandbox(SandboxSnapshot{
		ID: "box-a", RevisionID: "rev-a", Provider: "sysbox", Generation: 1,
		State: SandboxQuarantined, Version: 1, CreatedAt: now, UpdatedAt: now,
		ProviderHandle: differentHandle, QuarantineReason: "provision failed",
	})
	require.ErrorIs(t, err, ErrInvalidSandbox)
}

func TestRehydrateSandboxAllowsDestroyRetryPendingOperation(t *testing.T) {
	now := time.Now()
	handle, err := NewProviderHandle([]byte(`{"topology":"cf-box-a-g1","phase":"destroy","operation_key":"destroy:cf-box-a-g1:g2"}`))
	require.NoError(t, err)

	box, err := RehydrateSandbox(SandboxSnapshot{
		ID: "box-a", RevisionID: "rev-a", Provider: "sysbox", Generation: 3,
		State: SandboxDestroying, Version: 8, CreatedAt: now, UpdatedAt: now,
		ProviderHandle: handle, ProviderInstanceKey: "cf-box-a-g1",
	})

	require.NoError(t, err)
	require.Equal(t, SandboxDestroying, box.State())
	require.True(t, box.ProviderHandle().Valid())
	require.Empty(t, box.ProviderOperation().ExternalID)
}

func TestRehydrateSandboxRejectsPartialDestroyRetryIdentity(t *testing.T) {
	now := time.Now()
	handle, err := NewProviderHandle([]byte(`{"topology":"cf-box-a-g1"}`))
	require.NoError(t, err)
	base := SandboxSnapshot{
		ID: "box-a", RevisionID: "rev-a", Provider: "sysbox", Generation: 3,
		State: SandboxDestroying, Version: 8, CreatedAt: now, UpdatedAt: now,
	}

	withHandleOnly := base
	withHandleOnly.ProviderHandle = handle
	_, err = RehydrateSandbox(withHandleOnly)
	require.ErrorIs(t, err, ErrInvalidSandbox)

	withInstanceOnly := base
	withInstanceOnly.ProviderInstanceKey = "cf-box-a-g1"
	_, err = RehydrateSandbox(withInstanceOnly)
	require.ErrorIs(t, err, ErrInvalidSandbox)
}

func TestSandboxSnapshotDefensivelyCopiesProviderData(t *testing.T) {
	box := newTestSandbox(t)
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, box.MarkProviderRun(successfulOperation(t)))

	snapshot := box.Snapshot()
	raw := snapshot.ProviderHandle.RawMessage()
	raw[0] = 'X'
	require.JSONEq(t, `{"topology_id":"topology-1"}`, string(box.ProviderHandle().RawMessage()))

	restored, err := RehydrateSandbox(snapshot)
	require.NoError(t, err)
	restoredRaw := snapshot.ProviderOperation.Handle.RawMessage()
	restoredRaw[0] = 'Y'
	require.JSONEq(t, `{"topology_id":"topology-1"}`, string(restored.ProviderOperation().Handle.RawMessage()))
}

func TestSandboxRejectsInvalidTransitions(t *testing.T) {
	t.Run("pending cannot become ready", func(t *testing.T) {
		box := newTestSandbox(t)
		require.ErrorIs(t, box.MarkReady(HealthObservation{Status: HealthHealthy}, 1), ErrInvalidTransition)
		require.Equal(t, SandboxPending, box.State())
		require.Equal(t, int64(0), box.Version())
	})

	t.Run("provider run requires provisioning", func(t *testing.T) {
		box := newTestSandbox(t)
		err := box.MarkProviderRun(ProviderOperation{ExternalID: "run-1", Status: OperationRunning})
		require.ErrorIs(t, err, ErrInvalidTransition)
		require.Equal(t, int64(0), box.Version())
	})

	t.Run("ready cannot return to provisioning", func(t *testing.T) {
		box := newTestSandbox(t)
		require.NoError(t, box.MarkProvisioning())
		require.NoError(t, box.MarkProviderRun(successfulOperation(t)))
		require.NoError(t, box.MarkInitializing(HealthObservation{Status: HealthHealthy}, 1))
		require.NoError(t, box.MarkVerifying(1))
		require.NoError(t, box.MarkReady(HealthObservation{Status: HealthHealthy}, 1))
		require.ErrorIs(t, box.MarkProvisioning(), ErrInvalidTransition)
		require.Equal(t, SandboxReady, box.State())
		require.Equal(t, int64(5), box.Version())
	})
}

func TestSandboxInitializingRequiresSuccessfulOperationAndHandle(t *testing.T) {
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

			require.Error(t, box.MarkInitializing(HealthObservation{Status: HealthHealthy}, 1))
			require.Equal(t, SandboxProvisioning, box.State())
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

func TestClearPendingProviderOperationForRetry(t *testing.T) {
	box := newTestSandbox(t)
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, box.MarkProviderRun(providerOperation(t, "run-1", OperationPending)))

	require.NoError(t, box.ClearPendingProviderOperationForRetry())
	require.Empty(t, box.ProviderOperation().ExternalID)
	require.Empty(t, box.ProviderInstanceKey())
	require.False(t, box.ProviderHandle().Valid())
	require.Equal(t, SandboxProvisioning, box.State())
}

func TestClearPendingProviderOperationRejectsUnsafeStates(t *testing.T) {
	box := newTestSandbox(t)
	require.ErrorIs(t, box.ClearPendingProviderOperationForRetry(), ErrInvalidTransition)
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, box.MarkProviderRun(providerOperation(t, "run-1", OperationRunning)))
	require.ErrorIs(t, box.ClearPendingProviderOperationForRetry(), ErrInvalidProviderOperation)
}

func TestProviderInstanceKeyIsOpaqueAndCannotChange(t *testing.T) {
	box := newTestSandbox(t)
	require.NoError(t, box.MarkProvisioning())
	operation := providerOperation(t, "run-1", OperationRunning)
	operation.InstanceKey = "workspace/team-a/easy"
	require.NoError(t, box.MarkProviderRun(operation))
	require.Equal(t, "workspace/team-a/easy", box.ProviderInstanceKey())
	require.Equal(t, "workspace/team-a/easy", box.Snapshot().ProviderInstanceKey)

	operation.Status = OperationSucceeded
	operation.InstanceKey = "workspace/changed"
	require.ErrorIs(t, box.MarkProviderRun(operation), ErrInvalidProviderOperation)
	require.Equal(t, "workspace/team-a/easy", box.ProviderInstanceKey())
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
		{name: "initializing", setup: func(box *Sandbox) {
			require.NoError(t, box.MarkProvisioning())
			require.NoError(t, box.MarkProviderRun(successfulOperation(t)))
			require.NoError(t, box.MarkInitializing(HealthObservation{Status: HealthHealthy}, 1))
		}, want: 4},
		{name: "verifying", setup: func(box *Sandbox) {
			require.NoError(t, box.MarkProvisioning())
			require.NoError(t, box.MarkProviderRun(successfulOperation(t)))
			require.NoError(t, box.MarkInitializing(HealthObservation{Status: HealthHealthy}, 1))
			require.NoError(t, box.MarkVerifying(1))
		}, want: 5},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			box := newTestSandbox(t)
			tt.setup(&box)

			require.NoError(t, box.Quarantine("health check failed"))
			require.Equal(t, SandboxQuarantined, box.State())
			require.Equal(t, "health check failed", box.QuarantineReason())
			require.Equal(t, tt.want, box.Version())
		})
	}
}

func TestSandboxQuarantineRequiresReason(t *testing.T) {
	box := newTestSandbox(t)

	err := box.Quarantine("")

	require.ErrorIs(t, err, ErrQuarantineReasonRequired)
	require.Equal(t, SandboxPending, box.State())
	require.Equal(t, int64(0), box.Version())
}

func TestSandboxCannotTransitionAfterQuarantine(t *testing.T) {
	box := newTestSandbox(t)
	require.NoError(t, box.Quarantine("invalid provider configuration"))

	require.ErrorIs(t, box.MarkProvisioning(), ErrInvalidTransition)
	require.ErrorIs(t, box.MarkReady(HealthObservation{Status: HealthHealthy}, 1), ErrInvalidTransition)
	require.ErrorIs(t, box.Quarantine("another reason"), ErrInvalidTransition)
	require.Equal(t, int64(1), box.Version())
}

func TestSandboxInitializationTransitionsRequireCurrentGeneration(t *testing.T) {
	box := newTestSandbox(t)
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, box.MarkProviderRun(successfulOperation(t)))
	for _, generation := range []int64{0, 2} {
		require.ErrorIs(t, box.MarkInitializing(HealthObservation{Status: HealthHealthy}, generation), ErrGenerationMismatch)
	}
	require.NoError(t, box.MarkInitializing(HealthObservation{Status: HealthHealthy}, 1))
	require.ErrorIs(t, box.MarkVerifying(2), ErrGenerationMismatch)
	require.NoError(t, box.MarkVerifying(1))
	require.ErrorIs(t, box.MarkReady(HealthObservation{Status: HealthHealthy}, 2), ErrGenerationMismatch)
	require.NoError(t, box.MarkReady(HealthObservation{Status: HealthHealthy}, 1))
}

func TestSandboxVerificationCanReturnToInitializationForBoundedRepair(t *testing.T) {
	box := newTestSandbox(t)
	require.NoError(t, box.MarkProvisioning())
	require.NoError(t, box.MarkProviderRun(successfulOperation(t)))
	require.NoError(t, box.MarkInitializing(HealthObservation{Status: HealthHealthy}, 1))
	require.NoError(t, box.MarkVerifying(1))
	require.ErrorIs(t, box.MarkReinitializing(2), ErrGenerationMismatch)
	require.NoError(t, box.MarkReinitializing(1))
	require.Equal(t, SandboxInitializing, box.State())
}

func TestRehydrateSandboxAcceptsLegacyReadySnapshotAndNewActiveStates(t *testing.T) {
	now := time.Now()
	op := successfulOperation(t)
	for _, snapshot := range []SandboxSnapshot{
		{ID: "legacy", RevisionID: "rev", Provider: "sysbox", Generation: 1, State: SandboxReady, ProviderHandle: op.Handle, ProviderOperation: op, Version: 3, CreatedAt: now, UpdatedAt: now},
		{ID: "initializing", RevisionID: "rev", Provider: "sysbox", Generation: 1, State: SandboxInitializing, ProviderHandle: op.Handle, ProviderOperation: op, Version: 3, CreatedAt: now, UpdatedAt: now},
		{ID: "verifying", RevisionID: "rev", Provider: "sysbox", Generation: 1, State: SandboxVerifying, ProviderHandle: op.Handle, ProviderOperation: op, Version: 4, CreatedAt: now, UpdatedAt: now},
	} {
		box, err := RehydrateSandbox(snapshot)
		require.NoError(t, err)
		require.Equal(t, snapshot.State, box.State())
	}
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

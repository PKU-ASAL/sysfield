package sandbox

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSandboxBeginDestroyFencesGeneration(t *testing.T) {
	s, err := NewSandbox("sb", "rev", "sysbox")
	if err != nil {
		t.Fatal(err)
	}
	old := s.Generation()
	generation, err := s.BeginDestroy()
	if err != nil {
		t.Fatal(err)
	}
	if generation != old+1 || s.Generation() != old+1 || s.State() != SandboxDestroying {
		t.Fatalf("expected fenced destroying state, got generation=%d state=%s", s.Generation(), s.State())
	}
	if _, err := s.BeginDestroy(); err != ErrInvalidTransition {
		t.Fatalf("duplicate destroy error = %v", err)
	}
}

func TestSandboxDestroyTerminalTransitionsAreFenced(t *testing.T) {
	s, _ := NewSandbox("sb", "rev", "sysbox")
	generation, _ := s.BeginDestroy()
	if err := s.MarkDestroyed(generation - 1); err != ErrGenerationMismatch {
		t.Fatalf("stale success = %v", err)
	}
	if err := s.MarkDestroyFailed(generation, "provider timeout"); err != nil {
		t.Fatal(err)
	}
	if s.State() != SandboxDestroyFailed {
		t.Fatalf("state = %s", s.State())
	}
	if err := s.MarkDestroyed(generation); err != ErrInvalidTransition {
		t.Fatalf("late success = %v", err)
	}
}

func TestRetryDestroyClearsConfirmedFailedOperationButRetainsProviderIdentity(t *testing.T) {
	s, err := NewSandbox("sb", "rev", "sysbox")
	require.NoError(t, err)
	handle, err := NewProviderHandle([]byte(`{"topology":"cf-sb-g1","phase":"destroy","operation_key":"destroy:cf-sb-g1:g2"}`))
	require.NoError(t, err)
	require.NoError(t, s.BeginProvision(ProviderOperation{
		ExternalID: "provision:cf-sb-g1", InstanceKey: "cf-sb-g1", Status: OperationSucceeded, Handle: handle,
	}))
	generation, err := s.BeginDestroy()
	require.NoError(t, err)
	require.NoError(t, s.MarkProviderRun(ProviderOperation{
		ExternalID: "destroy:cf-sb-g1:g2", InstanceKey: "cf-sb-g1", Status: OperationFailed, Handle: handle, Error: "failed run",
	}))
	require.NoError(t, s.MarkDestroyFailed(generation, "failed run"))

	retryGeneration, err := s.RetryDestroy()

	require.NoError(t, err)
	require.Equal(t, generation+1, retryGeneration)
	require.Equal(t, SandboxDestroying, s.State())
	require.Empty(t, s.ProviderOperation().ExternalID)
	require.True(t, s.ProviderHandle().Valid())
	require.Equal(t, "cf-sb-g1", s.ProviderInstanceKey())
}

func TestRetryDestroyRetainsUnresolvedOperationForReconciliation(t *testing.T) {
	s, err := NewSandbox("sb", "rev", "sysbox")
	require.NoError(t, err)
	handle, err := NewProviderHandle([]byte(`{"topology":"cf-sb-g1","phase":"destroy_ambiguous","operation_key":"destroy:cf-sb-g1:g2"}`))
	require.NoError(t, err)
	require.NoError(t, s.BeginProvision(ProviderOperation{
		ExternalID: "provision:cf-sb-g1", InstanceKey: "cf-sb-g1", Status: OperationSucceeded, Handle: handle,
	}))
	generation, err := s.BeginDestroy()
	require.NoError(t, err)
	require.NoError(t, s.MarkProviderRun(ProviderOperation{
		ExternalID: "destroy:cf-sb-g1:g2", InstanceKey: "cf-sb-g1", Status: OperationPending, Handle: handle,
	}))
	require.NoError(t, s.MarkDestroyFailed(generation, "delivery exhausted"))

	_, err = s.RetryDestroy()

	require.NoError(t, err)
	require.Equal(t, "destroy:cf-sb-g1:g2", s.ProviderOperation().ExternalID)
	require.Equal(t, OperationPending, s.ProviderOperation().Status)
}

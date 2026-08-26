package competition

import (
	"context"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

type abortStoreStub struct {
	operation    PreparationAbortOperation
	targets      []PreparationCleanupTarget
	observations map[string]PreparationCleanupObservation
	valueIDs     map[string][]string
	leaseIDs     map[string][]string
	completed    bool
}

func (s *abortStoreStub) ListPreparationCleanupAccessLeaseIDs(_ context.Context, target PreparationCleanupTarget) ([]string, error) {
	return append([]string(nil), s.leaseIDs[target.ID]...), nil
}

func (s *abortStoreStub) GetPreparationAbortOperation(context.Context, string) (PreparationAbortOperation, error) {
	return s.operation, nil
}
func (s *abortStoreStub) ListPreparationCleanupTargets(context.Context, string) ([]PreparationCleanupTarget, error) {
	return append([]PreparationCleanupTarget(nil), s.targets...), nil
}
func (s *abortStoreStub) ObservePreparationCleanupTarget(_ context.Context, target PreparationCleanupTarget) (PreparationCleanupObservation, error) {
	return s.observations[target.ID], nil
}
func (s *abortStoreStub) ListPreparationCleanupGeneratedValueIDs(_ context.Context, target PreparationCleanupTarget) ([]string, error) {
	return append([]string(nil), s.valueIDs[target.ID]...), nil
}
func (s *abortStoreStub) MarkPreparationCleanupTargetCleaning(_ context.Context, targetID string, destroyGeneration int64, now time.Time) error {
	for index := range s.targets {
		if s.targets[index].ID == targetID {
			s.targets[index].State = CleanupTargetCleaning
			s.targets[index].DestroyGeneration = destroyGeneration
			s.targets[index].UpdatedAt = now
		}
	}
	return nil
}
func (s *abortStoreStub) MarkPreparationCleanupTargetCleaned(_ context.Context, targetID string, now time.Time) error {
	for index := range s.targets {
		if s.targets[index].ID == targetID {
			s.targets[index].State = CleanupTargetCleaned
			s.targets[index].UpdatedAt = now
		}
	}
	return nil
}
func (s *abortStoreStub) BlockPreparationCleanupTarget(_ context.Context, targetID, class, message string, now time.Time) error {
	for index := range s.targets {
		if s.targets[index].ID == targetID {
			s.targets[index].State = CleanupTargetBlocked
			s.targets[index].BlockedClass = class
			s.targets[index].BlockedMessage = message
		}
	}
	s.operation.State = PreparationAbortBlocked
	return nil
}
func (s *abortStoreStub) CompletePreparationAbort(context.Context, string, time.Time) (AbortPreparationResult, error) {
	s.completed = true
	s.operation.State = PreparationAbortDone
	return AbortPreparationResult{Operation: s.operation}, nil
}

type abortDestroyStub struct {
	calls []string
	box   sandbox.Sandbox
}

func (s *abortDestroyStub) RequestDestroy(_ context.Context, id string, retry bool) (sandbox.Sandbox, error) {
	s.calls = append(s.calls, id)
	return s.box, nil
}

type generatedValueRetirerStub struct{ ids []string }

func (s *generatedValueRetirerStub) Retire(_ context.Context, id string) error {
	s.ids = append(s.ids, id)
	return nil
}

type ingressCleanupObserverStub struct {
	present bool
	calls   []string
}

func (s *ingressCleanupObserverStub) ObserveCleanupLease(_ context.Context, leaseID string) (bool, bool, error) {
	s.calls = append(s.calls, leaseID)
	return s.present, s.present, nil
}

func TestPreparationAbortWaitsForIngressRuntimeResidue(t *testing.T) {
	target := PreparationCleanupTarget{ID: "target", AbortOperationID: "abort", SandboxID: "sandbox", SandboxGeneration: 1, DestroyGeneration: 2, State: CleanupTargetCleaning}
	store := &abortStoreStub{
		operation:    PreparationAbortOperation{ID: "abort", State: PreparationAbortRunning, TargetCount: 1},
		targets:      []PreparationCleanupTarget{target},
		observations: map[string]PreparationCleanupObservation{"target": {SandboxExists: true, SandboxState: sandbox.SandboxDestroyed, SandboxGeneration: 2, NetworkReleased: true, AccessTerminal: true, ProfilesDeleted: true, GeneratedValuesRetired: true}},
		leaseIDs:     map[string][]string{"target": {"lease-a"}},
	}
	observer := &ingressCleanupObserverStub{present: true}
	coordinator := &PreparationAbortCoordinator{Store: store, Destroyer: &abortDestroyStub{}, Ingress: observer}
	err := coordinator.Run(context.Background(), "abort")
	var retry *sandbox.RetryAfterError
	require.ErrorAs(t, err, &retry)
	require.False(t, store.completed)

	observer.present = false
	require.NoError(t, coordinator.Run(context.Background(), "abort"))
	require.True(t, store.completed)
	require.Equal(t, []string{"lease-a", "lease-a"}, observer.calls)
}

func TestPreparationAbortFailsClosedWithoutIngressObserver(t *testing.T) {
	target := PreparationCleanupTarget{ID: "target", AbortOperationID: "abort", SandboxID: "sandbox", SandboxGeneration: 1, DestroyGeneration: 2, State: CleanupTargetCleaning}
	store := &abortStoreStub{
		operation:    PreparationAbortOperation{ID: "abort", State: PreparationAbortRunning, TargetCount: 1},
		targets:      []PreparationCleanupTarget{target},
		observations: map[string]PreparationCleanupObservation{"target": {SandboxExists: true, SandboxState: sandbox.SandboxDestroyed, SandboxGeneration: 2, NetworkReleased: true, AccessTerminal: true, ProfilesDeleted: true, GeneratedValuesRetired: true}},
	}
	coordinator := &PreparationAbortCoordinator{Store: store, Destroyer: &abortDestroyStub{}}

	err := coordinator.Run(context.Background(), "abort")
	require.EqualError(t, err, "ingress cleanup evidence is unavailable")
	require.False(t, store.completed)
	require.Equal(t, CleanupTargetCleaning, store.targets[0].State)
}

func TestPreparationAbortProvedAbsentStillRequiresIngressEvidence(t *testing.T) {
	target := PreparationCleanupTarget{ID: "target", AbortOperationID: "abort", SandboxID: "sandbox", SandboxGeneration: 1, State: CleanupTargetPending}
	store := &abortStoreStub{
		operation: PreparationAbortOperation{ID: "abort", State: PreparationAbortRunning, TargetCount: 1},
		targets:   []PreparationCleanupTarget{target},
		observations: map[string]PreparationCleanupObservation{"target": {
			SandboxProvedAbsent: true, NetworkReleased: true, AccessTerminal: true, ProfilesDeleted: true, GeneratedValuesRetired: true,
		}},
	}
	coordinator := &PreparationAbortCoordinator{Store: store, Destroyer: &abortDestroyStub{}}

	err := coordinator.Run(context.Background(), "abort")
	require.EqualError(t, err, "ingress cleanup evidence is unavailable")
	require.False(t, store.completed)
	require.Equal(t, CleanupTargetPending, store.targets[0].State)
}

func TestPreparationAbortCoordinatorDelegatesToGenericDestroyAndWaitsForEvidence(t *testing.T) {
	now := time.Date(2026, 8, 18, 14, 0, 0, 0, time.UTC)
	target := PreparationCleanupTarget{ID: "target-a", AbortOperationID: "abort-a", SandboxID: "sandbox-a", SandboxGeneration: 1, State: CleanupTargetPending}
	store := &abortStoreStub{
		operation: PreparationAbortOperation{ID: "abort-a", State: PreparationAbortRunning, TargetCount: 1}, targets: []PreparationCleanupTarget{target},
		observations: map[string]PreparationCleanupObservation{"target-a": {SandboxExists: true, SandboxState: sandbox.SandboxPending, SandboxGeneration: 1}},
		valueIDs:     map[string][]string{"target-a": {"value-a"}},
	}
	destroyed, err := sandbox.RehydrateSandbox(sandbox.SandboxSnapshot{ID: "sandbox-a", RevisionID: "revision-a", Provider: "sysbox", Generation: 2, State: sandbox.SandboxDestroyed, Version: 1, CreatedAt: now, UpdatedAt: now})
	require.NoError(t, err)
	destroyer := &abortDestroyStub{box: destroyed}
	values := &generatedValueRetirerStub{}
	coordinator := &PreparationAbortCoordinator{Store: store, Destroyer: destroyer, Values: values, Ingress: &ingressCleanupObserverStub{}, Now: func() time.Time { return now }}

	err = coordinator.Run(context.Background(), "abort-a")
	var retry *sandbox.RetryAfterError
	require.ErrorAs(t, err, &retry)
	require.Equal(t, []string{"sandbox-a"}, destroyer.calls)
	require.Equal(t, CleanupTargetCleaning, store.targets[0].State)
	require.False(t, store.completed)

	store.observations["target-a"] = PreparationCleanupObservation{
		SandboxExists: true, SandboxState: sandbox.SandboxDestroyed, SandboxGeneration: 2,
		NetworkReleased: true, AccessTerminal: true, ProfilesDeleted: true, GeneratedValuesRetired: false,
	}
	err = coordinator.Run(context.Background(), "abort-a")
	require.ErrorAs(t, err, &retry)
	require.Equal(t, []string{"value-a"}, values.ids)
	require.False(t, store.completed)

	store.observations["target-a"] = PreparationCleanupObservation{
		SandboxExists: true, SandboxState: sandbox.SandboxDestroyed, SandboxGeneration: 2,
		NetworkReleased: true, AccessTerminal: true, ProfilesDeleted: true, GeneratedValuesRetired: true,
	}
	require.NoError(t, coordinator.Run(context.Background(), "abort-a"))
	require.Equal(t, CleanupTargetCleaned, store.targets[0].State)
	require.True(t, store.completed)
}

func TestPreparationAbortCoordinatorBlocksGenerationMismatchAndDestroyFailure(t *testing.T) {
	for _, test := range []struct {
		name        string
		observation PreparationCleanupObservation
		class       string
	}{
		{name: "generation mismatch", observation: PreparationCleanupObservation{SandboxExists: true, SandboxState: sandbox.SandboxProvisioning, SandboxGeneration: 9}, class: AbortBlockGenerationMismatch},
		{name: "destroy failed", observation: PreparationCleanupObservation{SandboxExists: true, SandboxState: sandbox.SandboxDestroyFailed, SandboxGeneration: 2}, class: AbortBlockDestroyFailed},
	} {
		t.Run(test.name, func(t *testing.T) {
			target := PreparationCleanupTarget{ID: "target", AbortOperationID: "abort", SandboxID: "sandbox", SandboxGeneration: 1, State: CleanupTargetPending}
			store := &abortStoreStub{operation: PreparationAbortOperation{ID: "abort", State: PreparationAbortRunning, TargetCount: 1}, targets: []PreparationCleanupTarget{target}, observations: map[string]PreparationCleanupObservation{"target": test.observation}}
			coordinator := &PreparationAbortCoordinator{Store: store, Destroyer: &abortDestroyStub{}}
			require.NoError(t, coordinator.Run(context.Background(), "abort"))
			require.Equal(t, CleanupTargetBlocked, store.targets[0].State)
			require.Equal(t, test.class, store.targets[0].BlockedClass)
			require.Equal(t, PreparationAbortBlocked, store.operation.State)
		})
	}
}

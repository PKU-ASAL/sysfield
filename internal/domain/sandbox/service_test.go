package sandbox

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/stretchr/testify/require"
)

func TestPrepareScenarioCreatesSandboxesAtomically(t *testing.T) {
	store := newPreparationStore()
	revision, err := scenario.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR}`))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))
	service := NewService(store, store)

	ids, err := service.PrepareScenario(context.Background(), revision.ID, 2)
	require.NoError(t, err)
	require.Equal(t, []string{revision.ID + "-001", revision.ID + "-002"}, ids)
	require.Equal(t, 1, store.prepareCalls)
	require.Len(t, store.sandboxes, 2)

	again, err := service.PrepareScenario(context.Background(), revision.ID, 2)
	require.NoError(t, err)
	require.Equal(t, ids, again)
	require.Equal(t, 1, store.prepareCalls)
}

func TestPrepareScenarioRejectsInvalidCount(t *testing.T) {
	store := newPreparationStore()
	service := NewService(store, store)
	for _, count := range []int{0, 255} {
		_, err := service.PrepareScenario(context.Background(), "revision", count)
		require.Error(t, err)
	}
}

func TestPrepareScenarioRejectsUnknownTemplateBeforePersistence(t *testing.T) {
	store := newPreparationStore()
	revision, err := scenario.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR} ${CYBERFIELD_UNKNOWN}`))
	require.NoError(t, err)
	require.NoError(t, store.SaveRevision(context.Background(), revision))

	_, err = NewService(store, store).PrepareScenario(context.Background(), revision.ID, 2)
	require.ErrorContains(t, err, "unsupported")
	require.Empty(t, store.sandboxes)
	require.Zero(t, store.prepareCalls)
}

type memoryStore struct {
	revisions    map[string]scenario.ScenarioRevision
	sandboxes    map[string]Sandbox
	leases       map[string]NetworkLease
	prepareCalls int
	mutationMu   sync.Mutex
}

func newPreparationStore() *memoryStore {
	return &memoryStore{revisions: make(map[string]scenario.ScenarioRevision), sandboxes: make(map[string]Sandbox), leases: make(map[string]NetworkLease)}
}

func (s *memoryStore) SaveRevision(_ context.Context, revision scenario.ScenarioRevision) error {
	if _, exists := s.revisions[revision.ID]; exists {
		return scenario.ErrAlreadyExists
	}
	s.revisions[revision.ID] = revision
	return nil
}

func (s *memoryStore) GetRevision(_ context.Context, id string) (scenario.ScenarioRevision, error) {
	revision, ok := s.revisions[id]
	if !ok {
		return scenario.ScenarioRevision{}, scenario.ErrNotFound
	}
	return revision, nil
}

func (s *memoryStore) FindRevisionByDigest(context.Context, string, string) (scenario.ScenarioRevision, error) {
	return scenario.ScenarioRevision{}, scenario.ErrNotFound
}

func (s *memoryStore) ListScenarios(context.Context) ([]scenario.ScenarioRevision, error) { return nil, nil }


func (s *memoryStore) PrepareSandboxes(_ context.Context, boxes []Sandbox) error {
	for _, box := range boxes {
		if _, exists := s.sandboxes[box.ID()]; exists {
			return ErrAlreadyExists
		}
	}
	for _, box := range boxes {
		s.sandboxes[box.ID()] = box
	}
	s.prepareCalls++
	return nil
}

func (s *memoryStore) CreateSandboxes(ctx context.Context, boxes []Sandbox) error {
	return s.PrepareSandboxes(ctx, boxes)
}

func (s *memoryStore) GetSandbox(_ context.Context, id string) (Sandbox, error) {
	box, ok := s.sandboxes[id]
	if !ok {
		return Sandbox{}, ErrNotFound
	}
	return box, nil
}

func (s *memoryStore) ListSandboxes(context.Context) ([]Sandbox, error) { return nil, nil }

func (s *memoryStore) UpdateSandbox(_ context.Context, box Sandbox, _ int64) error {
	s.sandboxes[box.ID()] = box
	return nil
}

func (s *memoryStore) WithProviderMutationLock(ctx context.Context, _ string, fn func(context.Context) error) error {
	s.mutationMu.Lock()
	defer s.mutationMu.Unlock()
	return fn(ctx)
}

func (s *memoryStore) GetNetworkLease(_ context.Context, sandboxID string, generation int64) (NetworkLease, error) {
	lease, ok := s.leases[fmt.Sprintf("%s/%d", sandboxID, generation)]
	if !ok {
		return NetworkLease{}, ErrNotFound
	}
	return lease, nil
}

func (s *memoryStore) ResolveActiveNetworkLeaseGeneration(_ context.Context, sandboxID string) (int64, error) {
	var generation int64
	for _, lease := range s.leases {
		snapshot := lease.Snapshot()
		if snapshot.SandboxID != sandboxID || snapshot.State != NetworkLeaseActive {
			continue
		}
		if generation != 0 {
			return 0, ErrConflict
		}
		generation = snapshot.Generation
	}
	if generation == 0 {
		return 0, ErrNotFound
	}
	return generation, nil
}

func (s *memoryStore) ReleaseNetworkLease(_ context.Context, sandboxID string, generation int64, releasedAt time.Time, cooldown time.Duration) (NetworkLease, error) {
	key := fmt.Sprintf("%s/%d", sandboxID, generation)
	lease, ok := s.leases[key]
	if !ok {
		return NetworkLease{}, ErrNotFound
	}
	snapshot := lease.Snapshot()
	if snapshot.State == NetworkLeaseCooling {
		return lease, nil
	}
	reusableAt := releasedAt.Add(cooldown)
	snapshot.State = NetworkLeaseCooling
	snapshot.ReleasedAt = &releasedAt
	snapshot.ReusableAt = &reusableAt
	released, err := RehydrateNetworkLease(snapshot)
	if err != nil {
		return NetworkLease{}, err
	}
	s.leases[key] = released
	return released, nil
}

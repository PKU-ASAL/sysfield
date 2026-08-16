package workflow

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/infra/artifact"
	"github.com/stretchr/testify/require"
)

func TestPublishScenarioIsIdempotentByDigest(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, store)
	first, err := service.PublishScenario(context.Background(), "campus", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	second, err := service.PublishScenario(context.Background(), "campus", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	require.Equal(t, first.ID, second.ID)
	require.Len(t, store.revisions, 1)
}

func TestPublishScenarioBundleStoresAndUsesBundleIdentity(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\n"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte("topology"), 0644))
	raw, desc, err := artifact.BuildBundle(dir)
	require.NoError(t, err)
	store := newMemoryStore()
	service := NewServiceWithArtifacts(store, store, artifact.NewLocalStore(t.TempDir()))
	revision, err := service.PublishScenarioBundle(context.Background(), "campus", "sysbox", "topology.hcl", raw, desc)
	require.NoError(t, err)
	require.Equal(t, desc.Digest, revision.Digest)
	require.Equal(t, []byte("topology"), revision.Content())
	opened, err := service.artifacts.Open(context.Background(), desc)
	require.NoError(t, err)
	defer opened.Close()
	saved, err := io.ReadAll(opened)
	require.NoError(t, err)
	require.True(t, bytes.Equal(raw, saved))
}

func TestPublishRawBundleRejectsBeforeArtifactPut(t *testing.T) {
	store := newMemoryStore()
	artifacts := &countingArtifactStore{}
	service := NewServiceWithArtifacts(store, store, artifacts)
	_, err := service.PublishRawScenarioBundle(context.Background(), "campus", []byte("invalid"))
	require.Error(t, err)
	require.Zero(t, artifacts.puts)
}

func TestResolveRawBundleIsReadOnlyAndMatchesBundleIdentity(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\n"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte("resource \"sysbox_network\" \"campus\" { cidr = \"${CYBERFIELD_INSTANCE_CIDR}\" }"), 0644))
	raw, desc, err := artifact.BuildBundle(dir)
	require.NoError(t, err)
	store := newMemoryStore()
	artifacts := &countingArtifactStore{}
	service := NewServiceWithArtifacts(store, store, artifacts)
	resolution, err := service.ResolveRawScenarioBundle(context.Background(), "campus", raw)
	require.NoError(t, err)
	require.Equal(t, "campus-"+desc.Digest[:12], resolution.Revision.ID)
	require.Equal(t, desc.Digest, resolution.Revision.Digest)
	require.False(t, resolution.Exists)
	require.Zero(t, artifacts.puts)
	require.Empty(t, store.revisions)

	require.NoError(t, store.SaveRevision(context.Background(), resolution.Revision))
	existing, err := service.ResolveRawScenarioBundle(context.Background(), "campus", raw)
	require.NoError(t, err)
	require.True(t, existing.Exists)
	require.Equal(t, resolution.Revision.ID, existing.Revision.ID)
	require.Zero(t, artifacts.puts)
}

type countingArtifactStore struct{ puts int }

func (s *countingArtifactStore) Put(context.Context, io.Reader) (artifact.Descriptor, error) {
	s.puts++
	return artifact.Descriptor{}, nil
}
func (s *countingArtifactStore) Open(context.Context, artifact.Descriptor) (io.ReadCloser, error) {
	return nil, core.ErrNotFound
}

func TestPrepareScenarioCreatesSandboxesAndIntentsAtomically(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, store)
	revision, err := service.PublishScenario(context.Background(), "campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR}`))
	require.NoError(t, err)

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
	service := NewService(newMemoryStore(), newMemoryStore())
	for _, count := range []int{0, 255} {
		_, err := service.PrepareScenario(context.Background(), "revision", count)
		require.Error(t, err)
	}
}

func TestPrepareScenarioRejectsUnknownTemplateBeforePersistence(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, store)
	revision, err := service.PublishScenario(context.Background(), "campus", "sysbox", "topology.hcl", []byte(`${CYBERFIELD_INSTANCE_CIDR} ${CYBERFIELD_UNKNOWN}`))
	require.NoError(t, err)
	_, err = service.PrepareScenario(context.Background(), revision.ID, 2)
	require.ErrorContains(t, err, "unsupported")
	require.Empty(t, store.sandboxes)
	require.Zero(t, store.prepareCalls)
}

type memoryStore struct {
	revisions    map[string]core.ScenarioRevision
	sandboxes    map[string]core.Sandbox
	prepareCalls int
	leases       map[string]core.NetworkLease
}

func newMemoryStore() *memoryStore {
	return &memoryStore{revisions: map[string]core.ScenarioRevision{}, sandboxes: map[string]core.Sandbox{}, leases: map[string]core.NetworkLease{}}
}

func (m *memoryStore) GetNetworkLease(_ context.Context, sandboxID string, generation int64) (core.NetworkLease, error) {
	lease, ok := m.leases[fmt.Sprintf("%s/%d", sandboxID, generation)]
	if !ok {
		return core.NetworkLease{}, core.ErrNotFound
	}
	return lease, nil
}
func (m *memoryStore) ReleaseNetworkLease(context.Context, string, int64, time.Time, time.Duration) (core.NetworkLease, error) {
	return core.NetworkLease{}, core.ErrNotFound
}

func (m *memoryStore) SaveRevision(_ context.Context, revision core.ScenarioRevision) error {
	if _, exists := m.revisions[revision.ID]; exists {
		return core.ErrAlreadyExists
	}
	m.revisions[revision.ID] = revision
	return nil
}
func (m *memoryStore) GetRevision(_ context.Context, id string) (core.ScenarioRevision, error) {
	revision, ok := m.revisions[id]
	if !ok {
		return core.ScenarioRevision{}, core.ErrNotFound
	}
	return revision, nil
}
func (m *memoryStore) FindRevisionByDigest(_ context.Context, scenarioID, digest string) (core.ScenarioRevision, error) {
	for _, revision := range m.revisions {
		if revision.ScenarioID == scenarioID && revision.Digest == digest {
			return revision, nil
		}
	}
	return core.ScenarioRevision{}, core.ErrNotFound
}
func (m *memoryStore) PrepareSandboxes(_ context.Context, sandboxes []core.Sandbox) error {
	for _, box := range sandboxes {
		if _, exists := m.sandboxes[box.ID()]; exists {
			return core.ErrAlreadyExists
		}
	}
	for _, box := range sandboxes {
		m.sandboxes[box.ID()] = box
	}
	m.prepareCalls++
	return nil
}
func (m *memoryStore) CreateSandboxes(ctx context.Context, sandboxes []core.Sandbox) error {
	return m.PrepareSandboxes(ctx, sandboxes)
}
func (m *memoryStore) GetSandbox(_ context.Context, id string) (core.Sandbox, error) {
	box, ok := m.sandboxes[id]
	if !ok {
		return core.Sandbox{}, core.ErrNotFound
	}
	return box, nil
}
func (m *memoryStore) ListSandboxes(context.Context) ([]core.Sandbox, error) { return nil, nil }
func (m *memoryStore) UpdateSandbox(_ context.Context, box core.Sandbox, expected int64) error {
	current, ok := m.sandboxes[box.ID()]
	if !ok {
		return core.ErrNotFound
	}
	if current.Version() != expected {
		return core.ErrConflict
	}
	m.sandboxes[box.ID()] = box
	return nil
}

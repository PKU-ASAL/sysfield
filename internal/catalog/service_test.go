package catalog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPublishScenarioIsIdempotentByDigest(t *testing.T) {
	store := newMemoryStore()
	service := NewService(store, nil)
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
	raw, desc, err := BuildBundle(dir)
	require.NoError(t, err)
	store := newMemoryStore()
	artifacts := &memoryBundleStore{}
	service := NewServiceWithArtifacts(store, nil, artifacts)
	revision, err := service.PublishScenarioBundle(context.Background(), "campus", "sysbox", "topology.hcl", raw, desc)
	require.NoError(t, err)
	require.Equal(t, desc.Digest, revision.Digest)
	require.Equal(t, []byte("topology"), revision.Content())
	opened, err := artifacts.Open(context.Background(), desc)
	require.NoError(t, err)
	defer opened.Close()
	saved, err := io.ReadAll(opened)
	require.NoError(t, err)
	require.True(t, bytes.Equal(raw, saved))
}

func TestPublishRawBundleRejectsBeforeArtifactPut(t *testing.T) {
	store := newMemoryStore()
	artifacts := &countingArtifactStore{}
	service := NewServiceWithArtifacts(store, nil, artifacts)
	_, err := service.PublishRawScenarioBundle(context.Background(), "campus", []byte("invalid"))
	require.Error(t, err)
	require.Zero(t, artifacts.puts)
}

func TestResolveRawBundleIsReadOnlyAndMatchesBundleIdentity(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\n"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte("resource \"sysbox_network\" \"campus\" { cidr = \"${CYBERFIELD_INSTANCE_CIDR}\" }"), 0644))
	raw, desc, err := BuildBundle(dir)
	require.NoError(t, err)
	store := newMemoryStore()
	artifacts := &countingArtifactStore{}
	service := NewServiceWithArtifacts(store, nil, artifacts)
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

func (s *countingArtifactStore) Put(context.Context, io.Reader) (BundleDescriptor, error) {
	s.puts++
	return BundleDescriptor{}, nil
}
func (s *countingArtifactStore) Open(context.Context, BundleDescriptor) (io.ReadCloser, error) {
	return nil, ErrNotFound
}

type memoryBundleStore struct{ raw []byte }

func (s *memoryBundleStore) Put(_ context.Context, reader io.Reader) (BundleDescriptor, error) {
	raw, err := io.ReadAll(reader)
	if err != nil {
		return BundleDescriptor{}, err
	}
	s.raw = append([]byte(nil), raw...)
	digest := sha256.Sum256(raw)
	hexDigest := hex.EncodeToString(digest[:])
	return BundleDescriptor{Digest: hexDigest, Ref: "sha256:" + hexDigest, Size: int64(len(raw)), ManifestVersion: 1}, nil
}

func (s *memoryBundleStore) Open(context.Context, BundleDescriptor) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(s.raw)), nil
}

type memoryStore struct {
	revisions map[string]ScenarioRevision
}

func newMemoryStore() *memoryStore {
	return &memoryStore{revisions: map[string]ScenarioRevision{}}
}

func (m *memoryStore) SaveRevision(_ context.Context, revision ScenarioRevision) error {
	if _, exists := m.revisions[revision.ID]; exists {
		return ErrAlreadyExists
	}
	m.revisions[revision.ID] = revision
	return nil
}
func (m *memoryStore) GetRevision(_ context.Context, id string) (ScenarioRevision, error) {
	revision, ok := m.revisions[id]
	if !ok {
		return ScenarioRevision{}, ErrNotFound
	}
	return revision, nil
}
func (m *memoryStore) FindRevisionByDigest(_ context.Context, scenarioID, digest string) (ScenarioRevision, error) {
	for _, revision := range m.revisions {
		if revision.ScenarioID == scenarioID && revision.Digest == digest {
			return revision, nil
		}
	}
	return ScenarioRevision{}, ErrNotFound
}

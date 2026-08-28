package scenario

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

type verificationValidatorFake struct {
	raw   []byte
	nodes []string
	err   error
}

func (v *verificationValidatorFake) ValidateScenarioVerification(raw []byte, nodes []string) error {
	v.raw = append([]byte(nil), raw...)
	v.nodes = append([]string(nil), nodes...)
	return v.err
}

type observationValidatorFake struct {
	raw   []byte
	nodes []string
	err   error
}

func (v *observationValidatorFake) ValidateObservationManifest(raw []byte, nodes []string) error {
	v.raw = append([]byte(nil), raw...)
	v.nodes = append([]string(nil), nodes...)
	return v.err
}

type initializationValidatorFake struct {
	rawInit     []byte
	rawPlaybook []byte
	nodes       []string
	err         error
}

func (v *initializationValidatorFake) ValidateInitializationBundle(initRaw, playbookRaw []byte, nodes []string) error {
	v.rawInit = append([]byte(nil), initRaw...)
	v.rawPlaybook = append([]byte(nil), playbookRaw...)
	v.nodes = append([]string(nil), nodes...)
	return v.err
}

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
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "verification"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\nverification: verification/checks.yaml\n"), 0644))
	topology := []byte(`resource "sysbox_node" "web" {}`)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), topology, 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "verification", "checks.yaml"), []byte("checks"), 0o644))
	raw, desc, err := BuildBundle(dir)
	require.NoError(t, err)
	store := newMemoryStore()
	artifacts := &memoryBundleStore{}
	service := NewServiceWithArtifacts(store, nil, artifacts, WithScenarioVerificationValidator(&verificationValidatorFake{}))
	revision, err := service.PublishScenarioBundle(context.Background(), "campus", "sysbox", "topology.hcl", raw, desc)
	require.NoError(t, err)
	require.Equal(t, desc.Digest, revision.Digest)
	require.Equal(t, topology, revision.Content())
	opened, err := artifacts.Open(context.Background(), desc)
	require.NoError(t, err)
	defer opened.Close()
	saved, err := io.ReadAll(opened)
	require.NoError(t, err)
	require.True(t, bytes.Equal(raw, saved))
}

func TestPublishBundleRequiresVerificationAndRejectsTrailingScenarioDocument(t *testing.T) {
	for name, scenario := range map[string]string{
		"omitted verification": "name: campus\nprovider: sysbox\nsource: topology.hcl\n",
		"trailing document":    "name: campus\nprovider: sysbox\nsource: topology.hcl\nverification: verification/checks.yaml\n---\nname: shadow\n",
		"unknown field":        "name: campus\nprovider: sysbox\nsource: topology.hcl\nverification: verification/checks.yaml\nshadow: true\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(dir, "verification"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte(scenario), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte(`resource "sysbox_node" "web" {}`), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "verification", "checks.yaml"), []byte("checks"), 0o644))
			raw, _, err := BuildBundle(dir)
			require.NoError(t, err)
			artifacts := &countingArtifactStore{}
			service := NewServiceWithArtifacts(newMemoryStore(), nil, artifacts, WithScenarioVerificationValidator(&verificationValidatorFake{}))

			_, err = service.PublishRawScenarioBundle(context.Background(), "campus", raw)
			require.ErrorIs(t, err, ErrInvalidScenarioRevision)
			require.Zero(t, artifacts.puts)
		})
	}
}

func TestCompetitionEligibilityRevalidatesImmutableBundleAndRejectsLegacyRevision(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "verification"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\nverification: verification/checks.yaml\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte(`resource "sysbox_node" "web" {}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "verification", "checks.yaml"), []byte("checks"), 0o644))
	raw, _, err := BuildBundle(dir)
	require.NoError(t, err)
	store := newMemoryStore()
	artifacts := &memoryBundleStore{}
	service := NewServiceWithArtifacts(store, nil, artifacts, WithScenarioVerificationValidator(&verificationValidatorFake{}))
	verified, err := service.PublishRawScenarioBundle(ctx, "campus", raw)
	require.NoError(t, err)

	eligible, err := service.IsCompetitionEligibleRevision(ctx, verified.ID)
	require.NoError(t, err)
	require.True(t, eligible)

	legacy, err := service.PublishScenario(ctx, "legacy", "sysbox", "topology.hcl", []byte(`resource "sysbox_node" "web" {}`))
	require.NoError(t, err)
	eligible, err = service.IsCompetitionEligibleRevision(ctx, legacy.ID)
	require.NoError(t, err)
	require.False(t, eligible)
}

func TestPublishScenarioBundleCannotBypassVerificationValidation(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "verification"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\nverification: verification/checks.yaml\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte(`resource "sysbox_node" "web" {}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "verification", "checks.yaml"), []byte("invalid"), 0o644))
	raw, descriptor, err := BuildBundle(dir)
	require.NoError(t, err)
	artifacts := &countingArtifactStore{descriptor: descriptor}
	validationErr := errors.New("invalid verification checks")
	service := NewServiceWithArtifacts(newMemoryStore(), nil, artifacts, WithScenarioVerificationValidator(&verificationValidatorFake{err: validationErr}))

	_, err = service.PublishScenarioBundle(context.Background(), "campus", "sysbox", "topology.hcl", raw, descriptor)
	require.ErrorIs(t, err, validationErr)
	require.Zero(t, artifacts.puts)
}

func TestPublishScenarioBundleWithObservationManifest(t *testing.T) {
	root := filepath.Join("..", "..", "..", "assets", "scenarios", "test-small")
	raw, desc, err := BuildBundle(root)
	require.NoError(t, err)
	service := NewServiceWithArtifacts(
		newMemoryStore(),
		nil,
		&memoryBundleStore{},
		WithInitializationValidator(&initializationValidatorFake{}),
		WithScenarioVerificationValidator(&verificationValidatorFake{}),
		WithObservationManifestValidator(&observationValidatorFake{}),
	)

	revision, err := service.PublishScenarioBundle(context.Background(), "test-small", "sysbox", "topology.hcl", raw, desc)
	require.NoError(t, err)
	require.Equal(t, "test-small", revision.ScenarioID)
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
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "verification"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\nverification: verification/checks.yaml\n"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte("resource \"sysbox_network\" \"campus\" { cidr = \"${CYBERFIELD_INSTANCE_CIDR}\" }"), 0644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "verification", "checks.yaml"), []byte("checks"), 0o644))
	raw, desc, err := BuildBundle(dir)
	require.NoError(t, err)
	store := newMemoryStore()
	artifacts := &countingArtifactStore{}
	service := NewServiceWithArtifacts(store, nil, artifacts, WithScenarioVerificationValidator(&verificationValidatorFake{}))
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

func TestPublishRawBundleValidatesReferencedScenarioVerification(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "verification"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\nverification: verification/checks.yaml\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte(`resource "sysbox_node" "web" {}`), 0o644))
	checks := []byte("version: 1\nservice_checks: []\nnetwork_checks: []\n")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "verification", "checks.yaml"), checks, 0o644))
	raw, _, err := BuildBundle(dir)
	require.NoError(t, err)
	validator := &verificationValidatorFake{}
	service := NewServiceWithArtifacts(newMemoryStore(), nil, &memoryBundleStore{}, WithScenarioVerificationValidator(validator))

	_, err = service.PublishRawScenarioBundle(context.Background(), "campus", raw)
	require.NoError(t, err)
	require.Equal(t, checks, validator.raw)
	require.Equal(t, []string{"web"}, validator.nodes)
}

func TestPublishRawBundleValidatesTopologyMetadata(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "metadata"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "verification"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\nmetadata: metadata/topology.yaml\nverification: verification/checks.yaml\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte(`resource "sysbox_node" "web" {}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metadata", "topology.yaml"), []byte("version: 1\nnodes:\n  - {id: web, label: Web, kind: web, zone: dmz}\nlinks: []\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "verification", "checks.yaml"), []byte("version: 1\nservice_checks: []\nnetwork_checks: []\n"), 0o644))
	raw, _, err := BuildBundle(dir)
	require.NoError(t, err)
	service := NewServiceWithArtifacts(newMemoryStore(), nil, &memoryBundleStore{}, WithScenarioVerificationValidator(&verificationValidatorFake{}))

	_, err = service.PublishRawScenarioBundle(context.Background(), "campus", raw)
	require.NoError(t, err)
}

func TestPublishRawBundleValidatesObservationManifest(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "observation"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "verification"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\nobservation: observation/manifest.yaml\nverification: verification/checks.yaml\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte(`resource "sysbox_node" "web" {}`), 0o644))
	observationRaw := []byte("version: 1\nsources: []\n")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "observation", "manifest.yaml"), observationRaw, 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "verification", "checks.yaml"), []byte("version: 1\nservice_checks: []\nnetwork_checks: []\n"), 0o644))
	raw, _, err := BuildBundle(dir)
	require.NoError(t, err)
	validator := &observationValidatorFake{}
	service := NewServiceWithArtifacts(newMemoryStore(), nil, &memoryBundleStore{}, WithScenarioVerificationValidator(&verificationValidatorFake{}), WithObservationManifestValidator(validator))

	_, err = service.PublishRawScenarioBundle(context.Background(), "campus", raw)
	require.NoError(t, err)
	require.Equal(t, observationRaw, validator.raw)
	require.Equal(t, []string{"web"}, validator.nodes)
}

func TestGetRevisionTopologyMetadataLoadsValidatedBundleMetadata(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "metadata"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "verification"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\nmetadata: metadata/topology.yaml\nverification: verification/checks.yaml\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte(`resource "sysbox_node" "edge" {}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metadata", "topology.yaml"), []byte("version: 1\nnodes:\n  - {id: edge, label: Edge, kind: gateway, zone: ingress}\nlinks: []\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "verification", "checks.yaml"), []byte("version: 1\nservice_checks: []\nnetwork_checks: []\n"), 0o644))
	raw, _, err := BuildBundle(dir)
	require.NoError(t, err)
	store := newMemoryStore()
	artifacts := &memoryBundleStore{}
	service := NewServiceWithArtifacts(store, nil, artifacts, WithScenarioVerificationValidator(&verificationValidatorFake{}))
	revision, err := service.PublishRawScenarioBundle(ctx, "campus", raw)
	require.NoError(t, err)

	metadata, err := service.GetRevisionTopologyMetadata(ctx, revision.ID)
	require.NoError(t, err)
	require.Len(t, metadata.Nodes, 1)
	require.Equal(t, "edge", metadata.Nodes[0].ID)
}

func TestPublishRawBundleRejectsMetadataForUnknownNode(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "metadata"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "verification"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\nmetadata: metadata/topology.yaml\nverification: verification/checks.yaml\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte(`resource "sysbox_node" "web" {}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "metadata", "topology.yaml"), []byte("version: 1\nnodes:\n  - {id: database, label: Database, kind: database, zone: internal}\nlinks: []\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "verification", "checks.yaml"), []byte("version: 1\nservice_checks: []\nnetwork_checks: []\n"), 0o644))
	raw, _, err := BuildBundle(dir)
	require.NoError(t, err)
	artifacts := &countingArtifactStore{}
	service := NewServiceWithArtifacts(newMemoryStore(), nil, artifacts, WithScenarioVerificationValidator(&verificationValidatorFake{}))

	_, err = service.PublishRawScenarioBundle(context.Background(), "campus", raw)
	require.ErrorIs(t, err, ErrInvalidScenarioRevision)
	require.Zero(t, artifacts.puts)
}

func TestPublishRawBundleRejectsInvalidVerificationReferenceBeforeArtifactPut(t *testing.T) {
	for name, reference := range map[string]string{
		"traversal": "../checks.yaml",
		"absolute":  "/etc/checks.yaml",
		"missing":   "verification/missing.yaml",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\nverification: "+reference+"\n"), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte(`resource "sysbox_node" "web" {}`), 0o644))
			raw, _, err := BuildBundle(dir)
			require.NoError(t, err)
			artifacts := &countingArtifactStore{}
			service := NewServiceWithArtifacts(newMemoryStore(), nil, artifacts, WithScenarioVerificationValidator(&verificationValidatorFake{}))

			_, err = service.PublishRawScenarioBundle(context.Background(), "campus", raw)
			require.ErrorIs(t, err, ErrInvalidScenarioRevision)
			require.NotContains(t, err.Error(), dir)
			require.Zero(t, artifacts.puts)
		})
	}
}

func TestPublishRawBundleRequiresAndPropagatesVerificationValidator(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "verification"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\nverification: verification/checks.yaml\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "topology.hcl"), []byte(`resource "sysbox_node" "web" {}`), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "verification", "checks.yaml"), []byte("invalid"), 0o644))
	raw, _, err := BuildBundle(dir)
	require.NoError(t, err)

	artifacts := &countingArtifactStore{}
	service := NewServiceWithArtifacts(newMemoryStore(), nil, artifacts)
	_, err = service.PublishRawScenarioBundle(context.Background(), "campus", raw)
	require.ErrorContains(t, err, "verification validator is not configured")
	require.Zero(t, artifacts.puts)

	validationErr := errors.New("invalid verification checks")
	service = NewServiceWithArtifacts(newMemoryStore(), nil, artifacts, WithScenarioVerificationValidator(&verificationValidatorFake{err: validationErr}))
	_, err = service.PublishRawScenarioBundle(context.Background(), "campus", raw)
	require.ErrorIs(t, err, validationErr)
	require.Zero(t, artifacts.puts)
}

type countingArtifactStore struct {
	puts       int
	descriptor BundleDescriptor
}

func (s *countingArtifactStore) Put(context.Context, io.Reader) (BundleDescriptor, error) {
	s.puts++
	return s.descriptor, nil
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

func (m *memoryStore) ListScenarios(context.Context) ([]ScenarioRevision, error) { return nil, nil }


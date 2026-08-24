package catalog_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"path/filepath"
	"testing"

	"github.com/pku-asal/cyberfield/internal/catalog"
	"github.com/pku-asal/cyberfield/internal/initialization"
	"github.com/pku-asal/cyberfield/internal/observation"
	"github.com/pku-asal/cyberfield/internal/scenarioverify"
	"github.com/stretchr/testify/require"
)

func TestCampusRecordsScenarioBundleValidates(t *testing.T) {
	root := filepath.Join("..", "..", "scenarios", "campus-records")
	raw, _, err := catalog.BuildBundle(root)
	require.NoError(t, err)
	service := catalog.NewServiceWithArtifacts(
		&fixtureScenarioRepository{},
		nil,
		&fixtureBundleStore{},
		catalog.WithInitializationValidator(initialization.BundleValidator{}),
		catalog.WithScenarioVerificationValidator(scenarioverify.BundleValidator{}),
		catalog.WithObservationManifestValidator(observation.BundleValidator{}),
	)

	revision, err := service.PublishRawScenarioBundle(context.Background(), "campus-records", raw)
	require.NoError(t, err)
	require.Equal(t, "campus-records", revision.ScenarioID)
}

type fixtureScenarioRepository struct {
	revision catalog.ScenarioRevision
}

func (r *fixtureScenarioRepository) SaveRevision(_ context.Context, revision catalog.ScenarioRevision) error {
	r.revision = revision
	return nil
}

func (r *fixtureScenarioRepository) GetRevision(_ context.Context, id string) (catalog.ScenarioRevision, error) {
	if r.revision.ID != id {
		return catalog.ScenarioRevision{}, catalog.ErrNotFound
	}
	return r.revision, nil
}

func (r *fixtureScenarioRepository) FindRevisionByDigest(_ context.Context, scenarioID, digest string) (catalog.ScenarioRevision, error) {
	if r.revision.ScenarioID == scenarioID && r.revision.Digest == digest {
		return r.revision, nil
	}
	return catalog.ScenarioRevision{}, catalog.ErrNotFound
}

type fixtureBundleStore struct {
	raw []byte
}

func (s *fixtureBundleStore) Put(_ context.Context, reader io.Reader) (catalog.BundleDescriptor, error) {
	raw, err := io.ReadAll(reader)
	if err != nil {
		return catalog.BundleDescriptor{}, err
	}
	s.raw = append([]byte(nil), raw...)
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	return catalog.BundleDescriptor{Digest: digest, Ref: "sha256:" + digest, Size: int64(len(raw)), ManifestVersion: 1}, nil
}

func (s *fixtureBundleStore) Open(context.Context, catalog.BundleDescriptor) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(s.raw)), nil
}

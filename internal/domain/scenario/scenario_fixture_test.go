package scenario_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"path/filepath"
	"testing"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/initialization"
	"github.com/pku-asal/cyberfield/internal/domain/observation"
	"github.com/pku-asal/cyberfield/internal/domain/scenarioverify"
	"github.com/stretchr/testify/require"
)

func TestCampaignL3EasyScenarioBundleValidates(t *testing.T) {
	root := filepath.Join("..", "..", "..", "assets", "scenarios", "campaign-L3-easy")
	raw, _, err := scenario.BuildBundle(root)
	require.NoError(t, err)
	service := scenario.NewServiceWithArtifacts(
		&fixtureScenarioRepository{},
		nil,
		&fixtureBundleStore{},
		scenario.WithInitializationValidator(initialization.BundleValidator{}),
		scenario.WithScenarioVerificationValidator(scenarioverify.BundleValidator{}),
		scenario.WithObservationManifestValidator(observation.BundleValidator{}),
	)

	revision, err := service.PublishRawScenarioBundle(context.Background(), "campaign-L3-easy", raw)
	require.NoError(t, err)
	require.Equal(t, "campaign-L3-easy", revision.ScenarioID)
}

type fixtureScenarioRepository struct {
	revision scenario.ScenarioRevision
}

func (r *fixtureScenarioRepository) SaveRevision(_ context.Context, revision scenario.ScenarioRevision) error {
	r.revision = revision
	return nil
}

func (r *fixtureScenarioRepository) GetRevision(_ context.Context, id string) (scenario.ScenarioRevision, error) {
	if r.revision.ID != id {
		return scenario.ScenarioRevision{}, scenario.ErrNotFound
	}
	return r.revision, nil
}

func (r *fixtureScenarioRepository) FindRevisionByDigest(_ context.Context, scenarioID, digest string) (scenario.ScenarioRevision, error) {
	if r.revision.ScenarioID == scenarioID && r.revision.Digest == digest {
		return r.revision, nil
	}
	return scenario.ScenarioRevision{}, scenario.ErrNotFound
}

func (r *fixtureScenarioRepository) ListScenarios(context.Context) ([]scenario.ScenarioRevision, error) { return nil, nil }


type fixtureBundleStore struct {
	raw []byte
}

func (s *fixtureBundleStore) Put(_ context.Context, reader io.Reader) (scenario.BundleDescriptor, error) {
	raw, err := io.ReadAll(reader)
	if err != nil {
		return scenario.BundleDescriptor{}, err
	}
	s.raw = append([]byte(nil), raw...)
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	return scenario.BundleDescriptor{Digest: digest, Ref: "sha256:" + digest, Size: int64(len(raw)), ManifestVersion: 1}, nil
}

func (s *fixtureBundleStore) Open(context.Context, scenario.BundleDescriptor) (io.ReadCloser, error) {
	return io.NopCloser(bytes.NewReader(s.raw)), nil
}

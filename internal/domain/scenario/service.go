package scenario

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

type SandboxPreparer interface {
	PrepareScenario(context.Context, string, int) ([]string, error)
}

type Service struct {
	scenarios        ScenarioRepository
	preparer         SandboxPreparer
	artifacts        BundleStore
	initialization   InitializationBundleValidator
	verification     ScenarioVerificationValidator
	observation      ObservationManifestValidator
	networkPool      netip.Prefix
	reservedNetworks []netip.Prefix
}

type ServiceOption func(*Service)

func WithNetworkPreflight(pool netip.Prefix, reserved []netip.Prefix) ServiceOption {
	return func(s *Service) { s.networkPool = pool; s.reservedNetworks = append([]netip.Prefix(nil), reserved...) }
}

func WithInitializationValidator(validator InitializationBundleValidator) ServiceOption {
	return func(s *Service) { s.initialization = validator }
}

func WithScenarioVerificationValidator(validator ScenarioVerificationValidator) ServiceOption {
	return func(s *Service) { s.verification = validator }
}

func WithObservationManifestValidator(validator ObservationManifestValidator) ServiceOption {
	return func(s *Service) { s.observation = validator }
}

func NewServiceWithArtifacts(scenarios ScenarioRepository, preparer SandboxPreparer, artifacts BundleStore, options ...ServiceOption) *Service {
	s := &Service{scenarios: scenarios, preparer: preparer, artifacts: artifacts, networkPool: netip.MustParsePrefix("10.0.0.0/8")}
	for _, option := range options {
		option(s)
	}
	return s
}

func (s *Service) PublishScenarioBundle(ctx context.Context, scenarioID, provider, source string, raw []byte, descriptor BundleDescriptor) (ScenarioRevision, error) {
	parsed, err := s.validateRawScenarioBundle(scenarioID, raw)
	if err != nil {
		return ScenarioRevision{}, err
	}
	if parsed.provider != provider || parsed.source != source || parsed.descriptor != descriptor {
		return ScenarioRevision{}, fmt.Errorf("bundle descriptor mismatch")
	}
	return s.publishValidatedBundle(ctx, scenarioID, provider, source, raw, descriptor)
}

func (s *Service) PublishRawScenarioBundle(ctx context.Context, scenarioID string, raw []byte) (ScenarioRevision, error) {
	parsed, err := s.validateRawScenarioBundle(scenarioID, raw)
	if err != nil {
		return ScenarioRevision{}, err
	}
	return s.publishValidatedBundle(ctx, scenarioID, parsed.provider, parsed.source, raw, parsed.descriptor)
}

type parsedBundle struct {
	provider, source string
	descriptor       BundleDescriptor
}

type scenarioBundleManifest struct {
	Name           string `yaml:"name"`
	Provider       string `yaml:"provider"`
	Source         string `yaml:"source"`
	Initialization string `yaml:"initialization"`
	Verification   string `yaml:"verification"`
	Metadata       string `yaml:"metadata"`
	Observation    string `yaml:"observation"`
}

func (s *Service) validateRawScenarioBundle(scenarioID string, raw []byte) (parsedBundle, error) {
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	descriptor := BundleDescriptor{Digest: digest, Ref: "sha256:" + digest, Size: int64(len(raw)), ManifestVersion: 1}
	parent, err := os.MkdirTemp("", "cyberfield-bundle-validate-")
	if err != nil {
		return parsedBundle{}, err
	}
	defer os.RemoveAll(parent)
	root := filepath.Join(parent, "bundle")
	if err := ExtractBundle(bytes.NewReader(raw), root); err != nil {
		return parsedBundle{}, err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(root, "scenario.yaml"))
	if err != nil {
		return parsedBundle{}, fmt.Errorf("scenario.yaml: %w", err)
	}
	manifest, err := parseScenarioBundleManifest(manifestRaw)
	if err != nil {
		return parsedBundle{}, fmt.Errorf("%w: invalid scenario manifest", ErrInvalidScenarioRevision)
	}
	if manifest.Name != scenarioID || manifest.Provider == "" || !SafeBundleReference(manifest.Source) || !SafeBundleReference(manifest.Verification) {
		return parsedBundle{}, ErrInvalidScenarioRevision
	}
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(manifest.Source)))
	if err != nil {
		return parsedBundle{}, err
	}
	if err := s.validateTopologyContent(manifest.Provider, content); err != nil {
		return parsedBundle{}, err
	}
	nodes, err := ParseTopologyLogicalNodes(content)
	if err != nil {
		return parsedBundle{}, err
	}
	if manifest.Metadata != "" {
		if !SafeBundleReference(manifest.Metadata) {
			return parsedBundle{}, ErrInvalidScenarioRevision
		}
		metadataRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(manifest.Metadata)))
		if err != nil {
			return parsedBundle{}, err
		}
		if _, err := ValidateTopologyMetadata(metadataRaw, nodes); err != nil {
			return parsedBundle{}, err
		}
	}
	if manifest.Observation != "" {
		if !SafeBundleReference(manifest.Observation) {
			return parsedBundle{}, ErrInvalidScenarioRevision
		}
		observationRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(manifest.Observation)))
		if err != nil {
			return parsedBundle{}, err
		}
		if s.observation == nil {
			return parsedBundle{}, errors.New("observation validator is not configured")
		}
		if err := s.observation.ValidateObservationManifest(observationRaw, nodes); err != nil {
			return parsedBundle{}, err
		}
	}
	if manifest.Initialization != "" {
		if !SafeBundleReference(manifest.Initialization) {
			return parsedBundle{}, ErrInvalidScenarioRevision
		}
		initRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(manifest.Initialization)))
		if err != nil {
			return parsedBundle{}, err
		}
		playbookPath, err := initializationPlaybook(initRaw)
		if err != nil {
			return parsedBundle{}, err
		}
		playbookRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(playbookPath)))
		if err != nil {
			return parsedBundle{}, err
		}
		if s.initialization == nil {
			return parsedBundle{}, errors.New("initialization validator is not configured")
		}
		if err := s.initialization.ValidateInitializationBundle(initRaw, playbookRaw, nodes); err != nil {
			return parsedBundle{}, err
		}
	}
	verificationRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(manifest.Verification)))
	if err != nil {
		return parsedBundle{}, fmt.Errorf("%w: verification manifest unavailable", ErrInvalidScenarioRevision)
	}
	if s.verification == nil {
		return parsedBundle{}, errors.New("verification validator is not configured")
	}
	if err := s.verification.ValidateScenarioVerification(verificationRaw, nodes); err != nil {
		return parsedBundle{}, err
	}
	return parsedBundle{provider: manifest.Provider, source: manifest.Source, descriptor: descriptor}, nil
}

func parseScenarioBundleManifest(raw []byte) (scenarioBundleManifest, error) {
	var manifest scenarioBundleManifest
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&manifest); err != nil {
		return scenarioBundleManifest{}, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return scenarioBundleManifest{}, ErrInvalidScenarioRevision
	}
	return manifest, nil
}

func (s *Service) GetRevisionObservationManifest(ctx context.Context, revisionID string) ([]byte, error) {
	if s == nil || s.scenarios == nil || s.artifacts == nil || revisionID == "" {
		return nil, ErrInvalidScenarioRevision
	}
	revision, err := s.scenarios.GetRevision(ctx, revisionID)
	if err != nil {
		return nil, err
	}
	if revision.Bundle == nil {
		return nil, ErrNotFound
	}
	reader, err := s.artifacts.Open(ctx, *revision.Bundle)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	raw, err := io.ReadAll(reader)
	if err != nil {
		return nil, err
	}
	parent, err := os.MkdirTemp("", "cyberfield-bundle-observation-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(parent)
	root := filepath.Join(parent, "bundle")
	if err := ExtractBundle(bytes.NewReader(raw), root); err != nil {
		return nil, err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(root, "scenario.yaml"))
	if err != nil {
		return nil, err
	}
	manifest, err := parseScenarioBundleManifest(manifestRaw)
	if err != nil {
		return nil, ErrInvalidScenarioRevision
	}
	if manifest.Observation == "" {
		return nil, ErrNotFound
	}
	if !SafeBundleReference(manifest.Observation) {
		return nil, ErrInvalidScenarioRevision
	}
	return os.ReadFile(filepath.Join(root, filepath.FromSlash(manifest.Observation)))
}

func (s *Service) GetRevisionTopologyMetadata(ctx context.Context, revisionID string) (TopologyMetadata, error) {
	if s == nil || s.scenarios == nil || s.artifacts == nil || revisionID == "" {
		return TopologyMetadata{}, ErrInvalidScenarioRevision
	}
	revision, err := s.scenarios.GetRevision(ctx, revisionID)
	if err != nil {
		return TopologyMetadata{}, err
	}
	if revision.Bundle == nil {
		return TopologyMetadata{}, ErrNotFound
	}
	reader, err := s.artifacts.Open(ctx, *revision.Bundle)
	if err != nil {
		return TopologyMetadata{}, err
	}
	defer reader.Close()
	raw, err := io.ReadAll(reader)
	if err != nil {
		return TopologyMetadata{}, err
	}
	parent, err := os.MkdirTemp("", "cyberfield-bundle-metadata-")
	if err != nil {
		return TopologyMetadata{}, err
	}
	defer os.RemoveAll(parent)
	root := filepath.Join(parent, "bundle")
	if err := ExtractBundle(bytes.NewReader(raw), root); err != nil {
		return TopologyMetadata{}, err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(root, "scenario.yaml"))
	if err != nil {
		return TopologyMetadata{}, err
	}
	manifest, err := parseScenarioBundleManifest(manifestRaw)
	if err != nil {
		return TopologyMetadata{}, ErrInvalidScenarioRevision
	}
	if manifest.Metadata == "" {
		return TopologyMetadata{}, ErrNotFound
	}
	if !SafeBundleReference(manifest.Metadata) || !SafeBundleReference(manifest.Source) {
		return TopologyMetadata{}, ErrInvalidScenarioRevision
	}
	topologyRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(manifest.Source)))
	if err != nil {
		return TopologyMetadata{}, err
	}
	nodes, err := ParseTopologyLogicalNodes(topologyRaw)
	if err != nil {
		return TopologyMetadata{}, err
	}
	metadataRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(manifest.Metadata)))
	if err != nil {
		return TopologyMetadata{}, err
	}
	return ValidateTopologyMetadata(metadataRaw, nodes)
}

func initializationPlaybook(raw []byte) (string, error) {
	var header struct {
		Playbook string `yaml:"playbook"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&header); err != nil {
		return "", err
	}
	if !SafeBundleReference(header.Playbook) {
		return "", ErrInvalidScenarioRevision
	}
	return header.Playbook, nil
}

func (s *Service) ResolveRawScenarioBundle(ctx context.Context, scenarioID string, raw []byte) (ScenarioResolution, error) {
	parsed, err := s.validateRawScenarioBundle(scenarioID, raw)
	if err != nil {
		return ScenarioResolution{}, err
	}
	parent, err := os.MkdirTemp("", "cyberfield-bundle-resolve-")
	if err != nil {
		return ScenarioResolution{}, err
	}
	defer os.RemoveAll(parent)
	root := filepath.Join(parent, "bundle")
	if err := ExtractBundle(bytes.NewReader(raw), root); err != nil {
		return ScenarioResolution{}, err
	}
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(parsed.source)))
	if err != nil {
		return ScenarioResolution{}, err
	}
	desc := parsed.descriptor
	revision, err := NewScenarioRevisionWithBundle(scenarioID, parsed.provider, parsed.source, content, desc)
	if err != nil {
		return ScenarioResolution{}, err
	}
	existing, findErr := s.scenarios.FindRevisionByDigest(ctx, scenarioID, revision.Digest)
	if findErr == nil {
		return ScenarioResolution{Revision: existing, Exists: true}, nil
	}
	if !errors.Is(findErr, ErrNotFound) {
		return ScenarioResolution{}, findErr
	}
	return ScenarioResolution{Revision: revision}, nil
}

// ListScenarios returns the latest revision of every published scenario.
func (s *Service) ListScenarios(ctx context.Context) ([]ScenarioRevision, error) {
	if s == nil || s.scenarios == nil {
		return nil, ErrInvalidScenarioRevision
	}
	return s.scenarios.ListScenarios(ctx)
}

// IsCompetitionEligibleRevision revalidates the immutable Bundle instead of
// trusting mutable metadata. Legacy topology-only revisions remain valid for
// generic Sandbox use but are not eligible for Competition Challenges.
func (s *Service) IsCompetitionEligibleRevision(ctx context.Context, revisionID string) (bool, error) {
	if s == nil || s.scenarios == nil || revisionID == "" {
		return false, ErrInvalidScenarioRevision
	}
	revision, err := s.scenarios.GetRevision(ctx, revisionID)
	if err != nil {
		return false, err
	}
	if revision.Bundle == nil {
		return false, nil
	}
	if s.artifacts == nil || s.verification == nil {
		return false, ErrInvalidScenarioRevision
	}
	reader, err := s.artifacts.Open(ctx, *revision.Bundle)
	if err != nil {
		return false, fmt.Errorf("%w: bundle unavailable", ErrInvalidScenarioRevision)
	}
	defer reader.Close()
	raw, err := io.ReadAll(reader)
	if err != nil {
		return false, fmt.Errorf("%w: bundle unavailable", ErrInvalidScenarioRevision)
	}
	parsed, err := s.validateRawScenarioBundle(revision.ScenarioID, raw)
	if err != nil {
		return false, err
	}
	if parsed.provider != revision.Provider || parsed.source != revision.Source || parsed.descriptor != *revision.Bundle {
		return false, ErrInvalidScenarioRevision
	}
	return true, nil
}

func (s *Service) publishValidatedBundle(ctx context.Context, scenarioID, provider, source string, raw []byte, descriptor BundleDescriptor) (ScenarioRevision, error) {
	if s.artifacts == nil {
		return ScenarioRevision{}, fmt.Errorf("artifact store is not configured")
	}
	stored, err := s.artifacts.Put(ctx, bytes.NewReader(raw))
	if err != nil {
		return ScenarioRevision{}, err
	}
	if stored.Digest != descriptor.Digest || stored.Size != descriptor.Size || stored.Ref != descriptor.Ref {
		return ScenarioRevision{}, fmt.Errorf("bundle descriptor mismatch")
	}
	parent, err := os.MkdirTemp("", "cyberfield-bundle-")
	if err != nil {
		return ScenarioRevision{}, err
	}
	defer os.RemoveAll(parent)
	root := filepath.Join(parent, "bundle")
	if err := ExtractBundle(bytes.NewReader(raw), root); err != nil {
		return ScenarioRevision{}, err
	}
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(source)))
	if err != nil {
		return ScenarioRevision{}, err
	}
	revision, err := NewScenarioRevisionWithBundle(scenarioID, provider, source, content, stored)
	if err != nil {
		return ScenarioRevision{}, err
	}
	existing, err := s.scenarios.FindRevisionByDigest(ctx, scenarioID, revision.Digest)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return ScenarioRevision{}, err
	}
	if err := s.scenarios.SaveRevision(ctx, revision); err != nil {
		return ScenarioRevision{}, err
	}
	return revision, nil
}

func SafeBundleReference(v string) bool {
	return v != "" && !filepath.IsAbs(v) && filepath.ToSlash(filepath.Clean(v)) == v && v != ".." && !strings.HasPrefix(v, "../")
}
func TopologyLogicalNodes(name string) []string {
	raw, err := os.ReadFile(name)
	if err != nil {
		return nil
	}
	nodes, err := ParseTopologyLogicalNodes(raw)
	if err != nil {
		return nil
	}
	return nodes
}

func NewService(scenarios ScenarioRepository, preparer SandboxPreparer) *Service {
	return &Service{scenarios: scenarios, preparer: preparer}
}

func (s *Service) PublishScenario(ctx context.Context, scenarioID, provider, source string, content []byte) (ScenarioRevision, error) {
	if err := s.validateTopologyContent(provider, content); err != nil {
		return ScenarioRevision{}, err
	}
	revision, err := NewScenarioRevision(scenarioID, provider, source, content)
	if err != nil {
		return ScenarioRevision{}, err
	}
	existing, err := s.scenarios.FindRevisionByDigest(ctx, scenarioID, revision.Digest)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return ScenarioRevision{}, err
	}
	if err := s.scenarios.SaveRevision(ctx, revision); err != nil {
		if errors.Is(err, ErrAlreadyExists) {
			return s.scenarios.FindRevisionByDigest(ctx, scenarioID, revision.Digest)
		}
		return ScenarioRevision{}, err
	}
	return revision, nil
}

func (s *Service) validateTopologyContent(provider string, content []byte) error {
	if provider != "sysbox" || !s.networkPool.IsValid() {
		return nil
	}
	_, err := ValidateTopologyNetworks(content, s.networkPool, s.reservedNetworks)
	return err
}

func (s *Service) PrepareScenario(ctx context.Context, revisionID string, count int) ([]string, error) {
	if s.preparer == nil {
		return nil, errors.New("sandbox preparer is not configured")
	}
	return s.preparer.PrepareScenario(ctx, revisionID, count)
}

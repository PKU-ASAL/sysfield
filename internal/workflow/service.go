package workflow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"gopkg.in/yaml.v3"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/infra/artifact"
)

type Service struct {
	scenarios core.ScenarioRepository
	sandboxes interface {
		core.SandboxRepository
		core.SandboxPreparationStore
	}
	artifacts        artifact.Store
	networkPool      netip.Prefix
	reservedNetworks []netip.Prefix
}

type ServiceOption func(*Service)

func WithNetworkPreflight(pool netip.Prefix, reserved []netip.Prefix) ServiceOption {
	return func(s *Service) { s.networkPool = pool; s.reservedNetworks = append([]netip.Prefix(nil), reserved...) }
}

func NewServiceWithArtifacts(scenarios core.ScenarioRepository, sandboxes interface {
	core.SandboxRepository
	core.SandboxPreparationStore
}, artifacts artifact.Store, options ...ServiceOption) *Service {
	s := &Service{scenarios: scenarios, sandboxes: sandboxes, artifacts: artifacts, networkPool: netip.MustParsePrefix("10.0.0.0/8")}
	for _, option := range options {
		option(s)
	}
	return s
}

func (s *Service) PublishScenarioBundle(ctx context.Context, scenarioID, provider, source string, raw []byte, descriptor core.BundleDescriptor) (core.ScenarioRevision, error) {
	return s.publishValidatedBundle(ctx, scenarioID, provider, source, raw, descriptor)
}

func (s *Service) PublishRawScenarioBundle(ctx context.Context, scenarioID string, raw []byte) (core.ScenarioRevision, error) {
	parsed, err := s.validateRawScenarioBundle(scenarioID, raw)
	if err != nil {
		return core.ScenarioRevision{}, err
	}
	return s.publishValidatedBundle(ctx, scenarioID, parsed.provider, parsed.source, raw, parsed.descriptor)
}

type parsedBundle struct {
	provider, source string
	descriptor       core.BundleDescriptor
}

func (s *Service) validateRawScenarioBundle(scenarioID string, raw []byte) (parsedBundle, error) {
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	descriptor := core.BundleDescriptor{Digest: digest, Ref: "sha256:" + digest, Size: int64(len(raw)), ManifestVersion: 1}
	parent, err := os.MkdirTemp("", "cyberfield-bundle-validate-")
	if err != nil {
		return parsedBundle{}, err
	}
	defer os.RemoveAll(parent)
	root := filepath.Join(parent, "bundle")
	if err := artifact.ExtractBundle(bytes.NewReader(raw), root); err != nil {
		return parsedBundle{}, err
	}
	manifestRaw, err := os.ReadFile(filepath.Join(root, "scenario.yaml"))
	if err != nil {
		return parsedBundle{}, fmt.Errorf("scenario.yaml: %w", err)
	}
	var manifest struct {
		Name           string `yaml:"name"`
		Provider       string `yaml:"provider"`
		Source         string `yaml:"source"`
		Initialization string `yaml:"initialization"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(manifestRaw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&manifest); err != nil {
		return parsedBundle{}, err
	}
	if manifest.Name != scenarioID || manifest.Provider == "" || !safeBundleReference(manifest.Source) {
		return parsedBundle{}, core.ErrInvalidScenarioRevision
	}
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(manifest.Source)))
	if err != nil {
		return parsedBundle{}, err
	}
	if err := s.validateTopologyContent(manifest.Provider, content); err != nil {
		return parsedBundle{}, err
	}
	if manifest.Initialization != "" {
		if !safeBundleReference(manifest.Initialization) {
			return parsedBundle{}, core.ErrInvalidScenarioRevision
		}
		initRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(manifest.Initialization)))
		if err != nil {
			return parsedBundle{}, err
		}
		nodes := topologyLogicalNodes(filepath.Join(root, filepath.FromSlash(manifest.Source)))
		parsed, err := ParseInitializationManifest(initRaw, nodes)
		if err != nil {
			return parsedBundle{}, err
		}
		playbookRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(parsed.Playbook)))
		if err != nil {
			return parsedBundle{}, err
		}
		if err := ValidateInitializationPlaybook(playbookRaw); err != nil {
			return parsedBundle{}, err
		}
	}
	return parsedBundle{provider: manifest.Provider, source: manifest.Source, descriptor: descriptor}, nil
}

func (s *Service) ResolveRawScenarioBundle(ctx context.Context, scenarioID string, raw []byte) (core.ScenarioResolution, error) {
	parsed, err := s.validateRawScenarioBundle(scenarioID, raw)
	if err != nil {
		return core.ScenarioResolution{}, err
	}
	parent, err := os.MkdirTemp("", "cyberfield-bundle-resolve-")
	if err != nil {
		return core.ScenarioResolution{}, err
	}
	defer os.RemoveAll(parent)
	root := filepath.Join(parent, "bundle")
	if err := artifact.ExtractBundle(bytes.NewReader(raw), root); err != nil {
		return core.ScenarioResolution{}, err
	}
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(parsed.source)))
	if err != nil {
		return core.ScenarioResolution{}, err
	}
	desc := parsed.descriptor
	revision, err := core.NewScenarioRevisionWithBundle(scenarioID, parsed.provider, parsed.source, content, desc)
	if err != nil {
		return core.ScenarioResolution{}, err
	}
	existing, findErr := s.scenarios.FindRevisionByDigest(ctx, scenarioID, revision.Digest)
	if findErr == nil {
		return core.ScenarioResolution{Revision: existing, Exists: true}, nil
	}
	if !errors.Is(findErr, core.ErrNotFound) {
		return core.ScenarioResolution{}, findErr
	}
	return core.ScenarioResolution{Revision: revision}, nil
}

func (s *Service) publishValidatedBundle(ctx context.Context, scenarioID, provider, source string, raw []byte, descriptor core.BundleDescriptor) (core.ScenarioRevision, error) {
	if s.artifacts == nil {
		return core.ScenarioRevision{}, fmt.Errorf("artifact store is not configured")
	}
	stored, err := s.artifacts.Put(ctx, bytes.NewReader(raw))
	if err != nil {
		return core.ScenarioRevision{}, err
	}
	if stored.Digest != descriptor.Digest || stored.Size != descriptor.Size || stored.Ref != descriptor.Ref {
		return core.ScenarioRevision{}, fmt.Errorf("bundle descriptor mismatch")
	}
	parent, err := os.MkdirTemp("", "cyberfield-bundle-")
	if err != nil {
		return core.ScenarioRevision{}, err
	}
	defer os.RemoveAll(parent)
	root := filepath.Join(parent, "bundle")
	if err := artifact.ExtractBundle(bytes.NewReader(raw), root); err != nil {
		return core.ScenarioRevision{}, err
	}
	content, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(source)))
	if err != nil {
		return core.ScenarioRevision{}, err
	}
	revision, err := core.NewScenarioRevisionWithBundle(scenarioID, provider, source, content, stored)
	if err != nil {
		return core.ScenarioRevision{}, err
	}
	existing, err := s.scenarios.FindRevisionByDigest(ctx, scenarioID, revision.Digest)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, core.ErrNotFound) {
		return core.ScenarioRevision{}, err
	}
	if err := s.scenarios.SaveRevision(ctx, revision); err != nil {
		return core.ScenarioRevision{}, err
	}
	return revision, nil
}

func safeBundleReference(v string) bool {
	return v != "" && !filepath.IsAbs(v) && filepath.ToSlash(filepath.Clean(v)) == v && v != ".." && !strings.HasPrefix(v, "../")
}
func topologyLogicalNodes(name string) []string {
	raw, err := os.ReadFile(name)
	if err != nil {
		return nil
	}
	re := regexp.MustCompile(`resource\s+"sysbox_(?:node|router)"\s+"([A-Za-z0-9_-]+)"`)
	var out []string
	for _, m := range re.FindAllSubmatch(raw, -1) {
		out = append(out, string(m[1]))
	}
	return out
}

func NewService(scenarios core.ScenarioRepository, sandboxes interface {
	core.SandboxRepository
	core.SandboxPreparationStore
}) *Service {
	return &Service{scenarios: scenarios, sandboxes: sandboxes}
}

func (s *Service) PublishScenario(ctx context.Context, scenarioID, provider, source string, content []byte) (core.ScenarioRevision, error) {
	if err := s.validateTopologyContent(provider, content); err != nil {
		return core.ScenarioRevision{}, err
	}
	revision, err := core.NewScenarioRevision(scenarioID, provider, source, content)
	if err != nil {
		return core.ScenarioRevision{}, err
	}
	existing, err := s.scenarios.FindRevisionByDigest(ctx, scenarioID, revision.Digest)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, core.ErrNotFound) {
		return core.ScenarioRevision{}, err
	}
	if err := s.scenarios.SaveRevision(ctx, revision); err != nil {
		if errors.Is(err, core.ErrAlreadyExists) {
			return s.scenarios.FindRevisionByDigest(ctx, scenarioID, revision.Digest)
		}
		return core.ScenarioRevision{}, err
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
	if count < 1 || count > 254 {
		return nil, fmt.Errorf("instance count must be between 1 and 254")
	}
	revision, err := s.scenarios.GetRevision(ctx, revisionID)
	if err != nil {
		return nil, err
	}
	if err := ValidateInstanceTemplate(revision); err != nil {
		return nil, err
	}
	ids := make([]string, count)
	for i := range count {
		ids[i] = fmt.Sprintf("%s-%03d", revision.ID, i+1)
	}
	for attempt := 0; attempt < 8; attempt++ {
		boxes := make([]core.Sandbox, count)
		allExist := true
		partial := false
		for i := range count {
			box, getErr := s.sandboxes.GetSandbox(ctx, ids[i])
			if getErr == nil {
				if box.RevisionID() != revision.ID || box.Provider() != revision.Provider {
					return nil, core.ErrConflict
				}
				continue
			}
			if !errors.Is(getErr, core.ErrNotFound) {
				return nil, getErr
			}
			allExist = false
			boxes[i], err = core.NewSandboxForRevision(ids[i], revision)
			if err != nil {
				return nil, err
			}
		}
		for i := range boxes {
			if boxes[i].ID() == "" {
				partial = true
			}
		}
		if allExist {
			return ids, nil
		}
		if partial {
			if err := waitPrepareRetry(ctx, attempt); err != nil {
				return nil, err
			}
			continue
		}
		if err := s.sandboxes.PrepareSandboxes(ctx, boxes); err != nil {
			if errors.Is(err, core.ErrAlreadyExists) {
				if err := waitPrepareRetry(ctx, attempt); err != nil {
					return nil, err
				}
				continue
			}
			return nil, err
		}
		return ids, nil
	}
	return nil, core.ErrConflict
}

func waitPrepareRetry(ctx context.Context, attempt int) error {
	timer := time.NewTimer(time.Duration(attempt+1) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

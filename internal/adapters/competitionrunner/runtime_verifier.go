package competitionrunner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/pku-asal/cyberfield/internal/catalog"
	"github.com/pku-asal/cyberfield/internal/initialization"
	"github.com/pku-asal/cyberfield/internal/sandbox"
	"github.com/pku-asal/cyberfield/internal/scenarioverify"
	"gopkg.in/yaml.v3"
)

type RuntimeVerifier struct {
	sandboxes Store
	revisions catalog.ScenarioRepository
	bundles   catalog.BundleStore
	engine    *scenarioverify.Verifier
}

func NewRuntimeVerifier(sandboxes Store, revisions catalog.ScenarioRepository, bundles catalog.BundleStore, guest initialization.GuestExecutor, addresses scenarioverify.NodeAddressResolver) (*RuntimeVerifier, error) {
	if sandboxes == nil || revisions == nil || bundles == nil {
		return nil, scenarioverify.ErrVerifierUnavailable
	}
	engine, err := scenarioverify.New(guest, addresses)
	if err != nil {
		return nil, err
	}
	return &RuntimeVerifier{sandboxes: sandboxes, revisions: revisions, bundles: bundles, engine: engine}, nil
}

func (v *RuntimeVerifier) VerifyServices(ctx context.Context, sandboxID string, generation int64) error {
	topology, manifest, err := v.load(ctx, sandboxID, generation)
	if err != nil {
		return err
	}
	return retryVerifierDependency(v.engine.VerifyServices(ctx, topology, manifest))
}

func (v *RuntimeVerifier) VerifyNetwork(ctx context.Context, sandboxID string, generation int64) error {
	topology, manifest, err := v.load(ctx, sandboxID, generation)
	if err != nil {
		return err
	}
	return retryVerifierDependency(v.engine.VerifyNetwork(ctx, topology, manifest))
}

func (v *RuntimeVerifier) load(ctx context.Context, sandboxID string, generation int64) (string, scenarioverify.Manifest, error) {
	if v == nil || v.sandboxes == nil || v.revisions == nil || v.bundles == nil || v.engine == nil || sandboxID == "" || generation < 1 {
		return "", scenarioverify.Manifest{}, scenarioverify.ErrVerifierUnavailable
	}
	box, err := v.sandboxes.GetSandbox(ctx, sandboxID)
	if err != nil {
		return "", scenarioverify.Manifest{}, err
	}
	if box.ID() != sandboxID || box.Generation() != generation {
		return "", scenarioverify.Manifest{}, sandbox.ErrGenerationMismatch
	}
	if box.State() != sandbox.SandboxReady || box.ProviderInstanceKey() == "" {
		return "", scenarioverify.Manifest{}, fmt.Errorf("sandbox verification identity is not ready")
	}
	revision, err := v.revisions.GetRevision(ctx, box.RevisionID())
	if err != nil {
		return "", scenarioverify.Manifest{}, err
	}
	if err := sandbox.ValidateSandboxRevision(box, revision); err != nil || revision.Bundle == nil {
		return "", scenarioverify.Manifest{}, catalog.ErrInvalidScenarioRevision
	}
	raw, err := v.readBundle(ctx, *revision.Bundle)
	if err != nil {
		return "", scenarioverify.Manifest{}, err
	}
	manifest, err := runtimeManifest(raw, revision)
	if err != nil {
		return "", scenarioverify.Manifest{}, err
	}
	return box.ProviderInstanceKey(), manifest, nil
}

func (v *RuntimeVerifier) readBundle(ctx context.Context, descriptor catalog.BundleDescriptor) ([]byte, error) {
	if descriptor.Size < 1 {
		return nil, catalog.ErrInvalidScenarioRevision
	}
	reader, err := v.bundles.Open(ctx, descriptor)
	if err != nil {
		return nil, retryAfter(fmt.Errorf("open immutable scenario bundle: %w", err))
	}
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, descriptor.Size+1))
	if err != nil {
		return nil, retryAfter(fmt.Errorf("read immutable scenario bundle: %w", err))
	}
	if int64(len(raw)) != descriptor.Size {
		return nil, fmt.Errorf("immutable scenario bundle size mismatch")
	}
	digest := sha256.Sum256(raw)
	if hex.EncodeToString(digest[:]) != descriptor.Digest || descriptor.Ref != "sha256:"+descriptor.Digest || descriptor.ManifestVersion != 1 {
		return nil, fmt.Errorf("immutable scenario bundle digest mismatch")
	}
	return raw, nil
}

func retryVerifierDependency(err error) error {
	if !errors.Is(err, scenarioverify.ErrDependencyUnavailable) {
		return err
	}
	return retryAfter(err)
}

func retryAfter(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return &sandbox.RetryAfterError{After: time.Second, Cause: err}
}

func runtimeManifest(raw []byte, revision catalog.ScenarioRevision) (scenarioverify.Manifest, error) {
	parent, err := os.MkdirTemp("", "cyberfield-runtime-verify-")
	if err != nil {
		return scenarioverify.Manifest{}, err
	}
	defer os.RemoveAll(parent)
	root := filepath.Join(parent, "bundle")
	if err := catalog.ExtractBundle(bytes.NewReader(raw), root); err != nil {
		return scenarioverify.Manifest{}, err
	}
	scenarioRaw, err := os.ReadFile(filepath.Join(root, "scenario.yaml"))
	if err != nil {
		return scenarioverify.Manifest{}, catalog.ErrInvalidScenarioRevision
	}
	var header struct {
		Name           string `yaml:"name"`
		Provider       string `yaml:"provider"`
		Source         string `yaml:"source"`
		Initialization string `yaml:"initialization"`
		Verification   string `yaml:"verification"`
		Metadata       string `yaml:"metadata"`
		Observation    string `yaml:"observation"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(scenarioRaw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&header); err != nil {
		return scenarioverify.Manifest{}, catalog.ErrInvalidScenarioRevision
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return scenarioverify.Manifest{}, catalog.ErrInvalidScenarioRevision
	}
	if header.Name != revision.ScenarioID || header.Provider != revision.Provider || header.Source != revision.Source || !catalog.SafeBundleReference(header.Source) || !catalog.SafeBundleReference(header.Verification) {
		return scenarioverify.Manifest{}, catalog.ErrInvalidScenarioRevision
	}
	topologyRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(header.Source)))
	if err != nil {
		return scenarioverify.Manifest{}, catalog.ErrInvalidScenarioRevision
	}
	nodes, err := catalog.ParseTopologyLogicalNodes(topologyRaw)
	if err != nil {
		return scenarioverify.Manifest{}, err
	}
	verificationRaw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(header.Verification)))
	if err != nil {
		return scenarioverify.Manifest{}, catalog.ErrInvalidScenarioRevision
	}
	manifest, err := scenarioverify.ParseManifest(verificationRaw)
	if err != nil {
		return scenarioverify.Manifest{}, err
	}
	if err := manifest.ValidateNodes(nodes); err != nil {
		return scenarioverify.Manifest{}, err
	}
	return manifest, nil
}

var _ ScenarioVerifier = (*RuntimeVerifier)(nil)

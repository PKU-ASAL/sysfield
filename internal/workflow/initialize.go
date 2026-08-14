package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/pku-asal/cyberfield/internal/core"
	"github.com/pku-asal/cyberfield/internal/infra/artifact"
	"gopkg.in/yaml.v3"
)

type initializationStore interface {
	core.SandboxWorkflowStore
	core.InitializationRepository
}

type Initializer struct {
	revisions   core.ScenarioRepository
	store       initializationStore
	artifacts   artifact.Store
	values      *GeneratedValueService
	ansible     core.AnsibleExecutor
	sysboxURL   string
	maxAttempts int
}

func NewInitializer(revisions core.ScenarioRepository, store initializationStore, artifacts artifact.Store, values *GeneratedValueService, ansible core.AnsibleExecutor, sysboxURL string, maxAttempts int) *Initializer {
	return &Initializer{revisions: revisions, store: store, artifacts: artifacts, values: values, ansible: ansible, sysboxURL: sysboxURL, maxAttempts: maxAttempts}
}

func (h *Initializer) Handle(ctx context.Context, job core.InitializationJob) error {
	release := sandboxExecutionLocks.acquire(job.SandboxID)
	defer release()
	box, err := h.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation {
		return ErrDiscard
	}
	if box.State() == core.SandboxVerifying || box.State() == core.SandboxReady || box.State() == core.SandboxQuarantined {
		return nil
	}
	if box.State() != core.SandboxInitializing {
		return ErrDiscard
	}
	revision, err := h.revisions.GetRevision(ctx, box.RevisionID())
	if err != nil {
		return err
	}
	initialization, err := h.loadOrCreate(ctx, box, revision)
	if err != nil {
		return err
	}
	expectedInit := initialization.Version
	if err := initialization.MarkRunning(job.Generation); err != nil {
		return err
	}
	if err := h.store.UpdateInitialization(ctx, initialization, expectedInit); err != nil {
		return err
	}
	if revision.Bundle != nil {
		return h.runBundle(ctx, box, revision, initialization)
	}
	return h.handoffVerification(ctx, box, initialization)
}

func (h *Initializer) FinalizeFailure(ctx context.Context, job core.InitializationJob, _ error) error {
	box, err := h.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation || box.State() == core.SandboxReady || box.State() == core.SandboxQuarantined {
		return nil
	}
	initialization, err := h.store.GetInitialization(ctx, box.ID(), box.Generation())
	if errors.Is(err, core.ErrNotFound) {
		return quarantineWithoutInitialization(ctx, h.store, box, "initialization_exhausted")
	}
	if err != nil {
		return err
	}
	err = h.quarantine(ctx, box, initialization, "initialization_exhausted")
	if errors.Is(err, ErrDiscard) {
		return nil
	}
	return err
}

func (h *Initializer) loadOrCreate(ctx context.Context, box core.Sandbox, revision core.ScenarioRevision) (core.Initialization, error) {
	v, err := h.store.GetInitialization(ctx, box.ID(), box.Generation())
	if err == nil {
		return v, nil
	}
	if !errors.Is(err, core.ErrNotFound) {
		return v, err
	}
	digest := revision.Digest
	if revision.Bundle != nil {
		digest = revision.Bundle.Digest
	}
	v, err = core.NewInitialization(fmt.Sprintf("%s:%d", box.ID(), box.Generation()), box.ID(), box.Generation(), revision.ID, digest)
	if err != nil {
		return v, err
	}
	if err := h.store.SaveInitialization(ctx, v); err != nil {
		if errors.Is(err, core.ErrAlreadyExists) {
			return h.store.GetInitialization(ctx, box.ID(), box.Generation())
		}
		return v, err
	}
	return v, nil
}

func (h *Initializer) runBundle(ctx context.Context, box core.Sandbox, revision core.ScenarioRevision, initialization core.Initialization) error {
	root, manifest, nodes, cleanup, err := openInitializationBundle(ctx, h.artifacts, revision)
	if err != nil {
		return h.quarantine(ctx, box, initialization, "bundle_invalid")
	}
	defer cleanup()
	if h.values == nil || h.ansible == nil {
		return h.retryOrQuarantine(ctx, box, initialization, "worker_dependency")
	}
	values := make(map[string][]byte, len(manifest.Values))
	for _, definition := range manifest.Values {
		_, plain, ensureErr := h.values.Ensure(ctx, box.ID(), box.Generation(), definition)
		if ensureErr != nil {
			return &RetryAfterError{After: time.Second, Cause: errors.New("generated value unavailable")}
		}
		values[definition.Key] = plain
	}
	topology, err := sandboxTopology(box)
	if err != nil {
		return h.quarantine(ctx, box, initialization, "provider_coordinates")
	}
	result, runErr := h.ansible.Run(ctx, core.AnsibleRunRequest{BundleDir: root, Playbook: manifest.Playbook, SysboxURL: h.sysboxURL, Topology: topology, Nodes: nodes, Values: values, Timeout: time.Duration(manifest.TimeoutSeconds) * time.Second})
	if runErr != nil || result.ExitCode != 0 {
		return h.retryOrQuarantine(ctx, box, initialization, "ansible_failed")
	}
	return h.handoffVerification(ctx, box, initialization)
}

func (h *Initializer) retryOrQuarantine(ctx context.Context, box core.Sandbox, initialization core.Initialization, class string) error {
	if initialization.Attempt < h.maxAttempts {
		return &RetryAfterError{After: time.Second, Cause: errors.New(class)}
	}
	return h.quarantine(ctx, box, initialization, class)
}

func (h *Initializer) quarantine(ctx context.Context, box core.Sandbox, initialization core.Initialization, class string) error {
	if initialization.State == core.InitializationFailed {
		return h.finishQuarantine(ctx, box, class)
	}
	expectedInitialization := initialization.Version
	if err := initialization.MarkFailed(box.Generation(), class); err != nil {
		return err
	}
	expectedSandbox := box.Version()
	if err := box.Quarantine(class); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "reason": class})
	if err := h.store.FailInitialization(ctx, initialization, expectedInitialization, box, expectedSandbox, core.EventSandboxQuarantined, payload); err != nil {
		return err
	}
	return ErrDiscard
}

func (h *Initializer) finishQuarantine(ctx context.Context, box core.Sandbox, class string) error {
	expected := box.Version()
	if err := box.Quarantine(class); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "reason": class})
	if err := h.store.UpdateSandboxWithEvent(ctx, box, expected, core.EventSandboxQuarantined, payload); err != nil {
		return err
	}
	return ErrDiscard
}

func (h *Initializer) handoffVerification(ctx context.Context, box core.Sandbox, initialization core.Initialization) error {
	expectedInit := initialization.Version
	if err := initialization.MarkVerifying(box.Generation()); err != nil {
		return err
	}
	expected := box.Version()
	if err := box.MarkVerifying(box.Generation()); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "attempt": initialization.Attempt})
	jobPayload, _ := json.Marshal(core.VerificationJob{SandboxID: box.ID(), Generation: box.Generation()})
	intent := core.JobIntent{Key: fmt.Sprintf("verify:%s:%d", box.ID(), box.Generation()), Type: "verify_sandbox", Payload: jobPayload}
	return h.store.HandoffInitialization(ctx, initialization, expectedInit, box, expected, core.EventSandboxVerifying, payload, intent)
}

type InitializationVerifier struct {
	revisions   core.ScenarioRepository
	store       initializationStore
	artifacts   artifact.Store
	verifier    *ValueVerifier
	sysboxURL   string
	maxAttempts int
}

func NewInitializationVerifier(revisions core.ScenarioRepository, store initializationStore, artifacts artifact.Store, verifier *ValueVerifier, sysboxURL string, maxAttempts int) *InitializationVerifier {
	return &InitializationVerifier{revisions: revisions, store: store, artifacts: artifacts, verifier: verifier, sysboxURL: sysboxURL, maxAttempts: maxAttempts}
}

func (h *InitializationVerifier) Handle(ctx context.Context, job core.VerificationJob) error {
	release := sandboxExecutionLocks.acquire(job.SandboxID)
	defer release()
	box, err := h.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation {
		return ErrDiscard
	}
	if box.State() == core.SandboxReady || box.State() == core.SandboxQuarantined {
		return nil
	}
	if box.State() != core.SandboxVerifying {
		return ErrDiscard
	}
	initialization, err := h.store.GetInitialization(ctx, box.ID(), box.Generation())
	if err != nil {
		return err
	}
	revision, err := h.revisions.GetRevision(ctx, box.RevisionID())
	if err != nil {
		return err
	}
	verifiedKeys := []string(nil)
	if revision.Bundle != nil {
		_, manifest, _, cleanup, openErr := openInitializationBundle(ctx, h.artifacts, revision)
		if openErr != nil {
			return h.quarantine(ctx, box, initialization, "bundle_invalid")
		}
		defer cleanup()
		verifiedKeys = make([]string, len(manifest.Values))
		for i := range manifest.Values {
			verifiedKeys[i] = manifest.Values[i].Key
		}
		topology, coordinateErr := sandboxTopology(box)
		if coordinateErr != nil {
			return h.quarantine(ctx, box, initialization, "provider_coordinates")
		}
		lookup, ok := h.store.(generatedValueLookup)
		if !ok {
			return &RetryAfterError{After: time.Second, Cause: errors.New("generated value unavailable")}
		}
		for _, definition := range manifest.Verifications {
			value, getErr := lookup.GetGeneratedValue(ctx, box.ID(), box.Generation(), definition.Key)
			if getErr != nil {
				return &RetryAfterError{After: time.Second, Cause: errors.New("generated value unavailable")}
			}
			if h.verifier == nil {
				return &RetryAfterError{After: time.Second, Cause: errors.New("verification unavailable")}
			}
			verifyErr := h.verifier.VerifyEnvironment(ctx, topology, definition, value.Digest)
			if errors.Is(verifyErr, ErrDigestMismatch) {
				return h.reinitializeOrQuarantine(ctx, box, initialization, "verification_mismatch")
			}
			if verifyErr != nil {
				return &RetryAfterError{After: time.Second, Cause: errors.New("verification unavailable")}
			}
		}
	}
	alreadyVerified := initialization.State == core.InitializationVerified
	expectedInitialization := initialization.Version
	if !alreadyVerified {
		if err := initialization.MarkVerified(job.Generation); err != nil {
			return err
		}
	}
	expected := box.Version()
	if err := box.MarkReady(core.HealthObservation{Status: core.HealthHealthy}, job.Generation); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "attempt": initialization.Attempt})
	return h.store.CompleteInitialization(ctx, initialization, expectedInitialization, box, expected, verifiedKeys, core.EventSandboxReady, payload)
}

func (h *InitializationVerifier) FinalizeFailure(ctx context.Context, job core.VerificationJob, _ error) error {
	box, err := h.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation || box.State() == core.SandboxReady || box.State() == core.SandboxQuarantined {
		return nil
	}
	initialization, err := h.store.GetInitialization(ctx, box.ID(), box.Generation())
	if errors.Is(err, core.ErrNotFound) {
		return quarantineWithoutInitialization(ctx, h.store, box, "verification_exhausted")
	}
	if err != nil {
		return err
	}
	err = h.quarantine(ctx, box, initialization, "verification_exhausted")
	if errors.Is(err, ErrDiscard) {
		return nil
	}
	return err
}

type generatedValueLookup interface {
	GetGeneratedValue(context.Context, string, int64, string) (core.GeneratedValueInstance, error)
}

func (h *InitializationVerifier) reinitializeOrQuarantine(ctx context.Context, box core.Sandbox, initialization core.Initialization, class string) error {
	if initialization.Attempt >= h.maxAttempts {
		return h.quarantine(ctx, box, initialization, class)
	}
	expected := box.Version()
	if err := box.MarkReinitializing(box.Generation()); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "reason": class})
	jobPayload, _ := json.Marshal(core.InitializationJob{SandboxID: box.ID(), Generation: box.Generation()})
	intent := core.JobIntent{Key: fmt.Sprintf("initialize:%s:%d", box.ID(), box.Generation()), Type: "initialize_sandbox", Payload: jobPayload}
	return h.store.UpdateSandboxWithEventAndJobIntent(ctx, box, expected, core.EventSandboxInitializing, payload, intent)
}

func (h *InitializationVerifier) quarantine(ctx context.Context, box core.Sandbox, initialization core.Initialization, class string) error {
	if initialization.State == core.InitializationFailed {
		expected := box.Version()
		if err := box.Quarantine(class); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "reason": class})
		if err := h.store.UpdateSandboxWithEvent(ctx, box, expected, core.EventSandboxQuarantined, payload); err != nil {
			return err
		}
		return ErrDiscard
	}
	expectedInitialization := initialization.Version
	if err := initialization.MarkFailed(box.Generation(), class); err != nil {
		return err
	}
	expectedSandbox := box.Version()
	if err := box.Quarantine(class); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "reason": class})
	if err := h.store.FailInitialization(ctx, initialization, expectedInitialization, box, expectedSandbox, core.EventSandboxQuarantined, payload); err != nil {
		return err
	}
	return ErrDiscard
}

func openInitializationBundle(ctx context.Context, store artifact.Store, revision core.ScenarioRevision) (string, core.InitializationManifest, []string, func(), error) {
	emptyCleanup := func() {}
	if store == nil || revision.Bundle == nil {
		return "", core.InitializationManifest{}, nil, emptyCleanup, errors.New("artifact unavailable")
	}
	r, err := store.Open(ctx, *revision.Bundle)
	if err != nil {
		return "", core.InitializationManifest{}, nil, emptyCleanup, err
	}
	defer r.Close()
	parent, err := os.MkdirTemp("", "cyberfield-initialize-")
	if err != nil {
		return "", core.InitializationManifest{}, nil, emptyCleanup, err
	}
	cleanup := func() { _ = os.RemoveAll(parent) }
	root := filepath.Join(parent, "bundle")
	if err := artifact.ExtractBundle(r, root); err != nil {
		cleanup()
		return "", core.InitializationManifest{}, nil, emptyCleanup, err
	}
	scenarioRaw, err := os.ReadFile(filepath.Join(root, "scenario.yaml"))
	if err != nil {
		cleanup()
		return "", core.InitializationManifest{}, nil, emptyCleanup, err
	}
	var scenario struct {
		Source         string `yaml:"source"`
		Initialization string `yaml:"initialization"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(scenarioRaw))
	if err := decoder.Decode(&scenario); err != nil || !safeBundleReference(scenario.Source) || !safeBundleReference(scenario.Initialization) {
		cleanup()
		return "", core.InitializationManifest{}, nil, emptyCleanup, errors.New("invalid scenario manifest")
	}
	nodes := topologyLogicalNodes(filepath.Join(root, filepath.FromSlash(scenario.Source)))
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(scenario.Initialization)))
	if err != nil {
		cleanup()
		return "", core.InitializationManifest{}, nil, emptyCleanup, err
	}
	manifest, err := ParseInitializationManifest(raw, nodes)
	if err != nil {
		cleanup()
		return "", core.InitializationManifest{}, nil, emptyCleanup, err
	}
	return root, manifest, nodes, cleanup, nil
}

func sandboxTopology(box core.Sandbox) (string, error) {
	var value struct {
		Topology   string `json:"topology"`
		TopologyID string `json:"topology_id"`
	}
	if json.Unmarshal(box.ProviderHandle().RawMessage(), &value) != nil {
		return "", errors.New("invalid provider coordinates")
	}
	if value.Topology != "" {
		return value.Topology, nil
	}
	if value.TopologyID != "" {
		return value.TopologyID, nil
	}
	return "", errors.New("missing provider coordinates")
}

func quarantineWithoutInitialization(ctx context.Context, store initializationStore, box core.Sandbox, class string) error {
	expected := box.Version()
	if err := box.Quarantine(class); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "reason": class})
	return store.UpdateSandboxWithEvent(ctx, box, expected, core.EventSandboxQuarantined, payload)
}

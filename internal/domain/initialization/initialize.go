package initialization

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"gopkg.in/yaml.v3"
)

type Initializer struct {
	revisions   scenario.ScenarioRepository
	store       WorkflowStore
	artifacts   scenario.BundleStore
	values      *GeneratedValueService
	ansible     AnsibleExecutor
	sysboxURL   string
	maxAttempts int
}

func NewInitializer(revisions scenario.ScenarioRepository, store WorkflowStore, artifacts scenario.BundleStore, values *GeneratedValueService, ansible AnsibleExecutor, sysboxURL string, maxAttempts int) *Initializer {
	return &Initializer{revisions: revisions, store: store, artifacts: artifacts, values: values, ansible: ansible, sysboxURL: sysboxURL, maxAttempts: maxAttempts}
}

func (h *Initializer) Handle(ctx context.Context, job InitializationJob) error {
	release := sandboxExecutionLocks.acquire(job.SandboxID)
	defer release()
	box, err := h.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation {
		return ErrDiscard
	}
	if box.State() == sandbox.SandboxVerifying || box.State() == sandbox.SandboxReady || box.State() == sandbox.SandboxQuarantined {
		return nil
	}
	if box.State() != sandbox.SandboxInitializing {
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

func (h *Initializer) FinalizeFailure(ctx context.Context, job InitializationJob, _ error) error {
	box, err := h.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation || box.State() == sandbox.SandboxReady || box.State() == sandbox.SandboxQuarantined {
		return nil
	}
	initialization, err := h.store.GetInitialization(ctx, box.ID(), box.Generation())
	if errors.Is(err, sandbox.ErrNotFound) {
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

func (h *Initializer) loadOrCreate(ctx context.Context, box sandbox.Sandbox, revision scenario.ScenarioRevision) (Initialization, error) {
	v, err := h.store.GetInitialization(ctx, box.ID(), box.Generation())
	if err == nil {
		return v, nil
	}
	if !errors.Is(err, sandbox.ErrNotFound) {
		return v, err
	}
	digest := revision.Digest
	if revision.Bundle != nil {
		digest = revision.Bundle.Digest
	}
	v, err = NewInitialization(fmt.Sprintf("%s:%d", box.ID(), box.Generation()), box.ID(), box.Generation(), revision.ID, digest)
	if err != nil {
		return v, err
	}
	if err := h.store.SaveInitialization(ctx, v); err != nil {
		if errors.Is(err, sandbox.ErrAlreadyExists) {
			return h.store.GetInitialization(ctx, box.ID(), box.Generation())
		}
		return v, err
	}
	return v, nil
}

func (h *Initializer) runBundle(ctx context.Context, box sandbox.Sandbox, revision scenario.ScenarioRevision, initialization Initialization) error {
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
	result, runErr := h.ansible.Run(ctx, AnsibleRunRequest{BundleDir: root, Playbook: manifest.Playbook, SysboxURL: h.sysboxURL, Topology: topology, Nodes: nodes, Values: values, Timeout: time.Duration(manifest.TimeoutSeconds) * time.Second})
	if runErr != nil || result.ExitCode != 0 {
		cause := errors.New("ansible_failed")
		if result.Diagnostics != "" {
			cause = fmt.Errorf("ansible_failed: %s", result.Diagnostics)
		}
		slog.WarnContext(ctx, "sandbox initialization Ansible run failed", "sandbox_id", box.ID(), "attempt", initialization.Attempt, "diagnostics", cause.Error())
		if initialization.Attempt < h.maxAttempts {
			return &RetryAfterError{After: time.Second, Cause: cause}
		}
		return h.quarantine(ctx, box, initialization, "ansible_failed")
	}
	return h.handoffVerification(ctx, box, initialization)
}

func (h *Initializer) retryOrQuarantine(ctx context.Context, box sandbox.Sandbox, initialization Initialization, class string) error {
	if initialization.Attempt < h.maxAttempts {
		return &RetryAfterError{After: time.Second, Cause: errors.New(class)}
	}
	return h.quarantine(ctx, box, initialization, class)
}

func (h *Initializer) quarantine(ctx context.Context, box sandbox.Sandbox, initialization Initialization, class string) error {
	if initialization.State == InitializationFailed {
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
	if err := h.store.FailInitialization(ctx, initialization, expectedInitialization, box, expectedSandbox, sandbox.EventSandboxQuarantined, payload); err != nil {
		return err
	}
	return ErrDiscard
}

func (h *Initializer) finishQuarantine(ctx context.Context, box sandbox.Sandbox, class string) error {
	expected := box.Version()
	if err := box.Quarantine(class); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "reason": class})
	if err := h.store.UpdateSandboxWithEvent(ctx, box, expected, sandbox.EventSandboxQuarantined, payload); err != nil {
		return err
	}
	return ErrDiscard
}

func (h *Initializer) handoffVerification(ctx context.Context, box sandbox.Sandbox, initialization Initialization) error {
	expectedInit := initialization.Version
	if err := initialization.MarkVerifying(box.Generation()); err != nil {
		return err
	}
	expected := box.Version()
	if err := box.MarkVerifying(box.Generation()); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "attempt": initialization.Attempt})
	jobPayload, _ := json.Marshal(VerificationJob{SandboxID: box.ID(), Generation: box.Generation()})
	intent := sandbox.JobIntent{Key: fmt.Sprintf("verify:%s:%d", box.ID(), box.Generation()), Type: "verify_sandbox", Payload: jobPayload}
	return h.store.HandoffInitialization(ctx, initialization, expectedInit, box, expected, sandbox.EventSandboxVerifying, payload, intent)
}

type InitializationVerifier struct {
	revisions   scenario.ScenarioRepository
	store       WorkflowStore
	artifacts   scenario.BundleStore
	verifier    *ValueVerifier
	sysboxURL   string
	maxAttempts int
}

func NewInitializationVerifier(revisions scenario.ScenarioRepository, store WorkflowStore, artifacts scenario.BundleStore, verifier *ValueVerifier, sysboxURL string, maxAttempts int) *InitializationVerifier {
	return &InitializationVerifier{revisions: revisions, store: store, artifacts: artifacts, verifier: verifier, sysboxURL: sysboxURL, maxAttempts: maxAttempts}
}

func (h *InitializationVerifier) Handle(ctx context.Context, job VerificationJob) error {
	release := sandboxExecutionLocks.acquire(job.SandboxID)
	defer release()
	box, err := h.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation {
		return ErrDiscard
	}
	if box.State() == sandbox.SandboxReady || box.State() == sandbox.SandboxQuarantined {
		return nil
	}
	if box.State() != sandbox.SandboxVerifying {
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
	alreadyVerified := initialization.State == InitializationVerified
	expectedInitialization := initialization.Version
	if !alreadyVerified {
		if err := initialization.MarkVerified(job.Generation); err != nil {
			return err
		}
	}
	expected := box.Version()
	if err := box.MarkReady(sandbox.HealthObservation{Status: sandbox.HealthHealthy}, job.Generation); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "attempt": initialization.Attempt})
	return h.store.CompleteInitialization(ctx, initialization, expectedInitialization, box, expected, verifiedKeys, sandbox.EventSandboxReady, payload)
}

func (h *InitializationVerifier) FinalizeFailure(ctx context.Context, job VerificationJob, _ error) error {
	box, err := h.store.GetSandbox(ctx, job.SandboxID)
	if err != nil {
		return err
	}
	if box.Generation() != job.Generation || box.State() == sandbox.SandboxReady || box.State() == sandbox.SandboxQuarantined {
		return nil
	}
	initialization, err := h.store.GetInitialization(ctx, box.ID(), box.Generation())
	if errors.Is(err, sandbox.ErrNotFound) {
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
	GetGeneratedValue(context.Context, string, int64, string) (GeneratedValueInstance, error)
}

func (h *InitializationVerifier) reinitializeOrQuarantine(ctx context.Context, box sandbox.Sandbox, initialization Initialization, class string) error {
	if initialization.Attempt >= h.maxAttempts {
		return h.quarantine(ctx, box, initialization, class)
	}
	expected := box.Version()
	if err := box.MarkReinitializing(box.Generation()); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "reason": class})
	jobPayload, _ := json.Marshal(InitializationJob{SandboxID: box.ID(), Generation: box.Generation()})
	intent := sandbox.JobIntent{Key: fmt.Sprintf("initialize:%s:%d", box.ID(), box.Generation()), Type: "initialize_sandbox", Payload: jobPayload}
	return h.store.UpdateSandboxWithEventAndJobIntent(ctx, box, expected, sandbox.EventSandboxInitializing, payload, intent)
}

func (h *InitializationVerifier) quarantine(ctx context.Context, box sandbox.Sandbox, initialization Initialization, class string) error {
	if initialization.State == InitializationFailed {
		expected := box.Version()
		if err := box.Quarantine(class); err != nil {
			return err
		}
		payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "reason": class})
		if err := h.store.UpdateSandboxWithEvent(ctx, box, expected, sandbox.EventSandboxQuarantined, payload); err != nil {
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
	if err := h.store.FailInitialization(ctx, initialization, expectedInitialization, box, expectedSandbox, sandbox.EventSandboxQuarantined, payload); err != nil {
		return err
	}
	return ErrDiscard
}

func openInitializationBundle(ctx context.Context, store scenario.BundleStore, revision scenario.ScenarioRevision) (string, InitializationManifest, []string, func(), error) {
	emptyCleanup := func() {}
	if store == nil || revision.Bundle == nil {
		return "", InitializationManifest{}, nil, emptyCleanup, errors.New("artifact unavailable")
	}
	r, err := store.Open(ctx, *revision.Bundle)
	if err != nil {
		return "", InitializationManifest{}, nil, emptyCleanup, err
	}
	defer r.Close()
	parent, err := os.MkdirTemp("", "cyberfield-initialize-")
	if err != nil {
		return "", InitializationManifest{}, nil, emptyCleanup, err
	}
	cleanup := func() { _ = os.RemoveAll(parent) }
	root := filepath.Join(parent, "bundle")
	if err := scenario.ExtractBundle(r, root); err != nil {
		cleanup()
		return "", InitializationManifest{}, nil, emptyCleanup, err
	}
	scenarioRaw, err := os.ReadFile(filepath.Join(root, "scenario.yaml"))
	if err != nil {
		cleanup()
		return "", InitializationManifest{}, nil, emptyCleanup, err
	}
	var scenarioDoc struct {
		Source         string `yaml:"source"`
		Initialization string `yaml:"initialization"`
	}
	decoder := yaml.NewDecoder(bytes.NewReader(scenarioRaw))
	if err := decoder.Decode(&scenarioDoc); err != nil || !scenario.SafeBundleReference(scenarioDoc.Source) || !scenario.SafeBundleReference(scenarioDoc.Initialization) {
		cleanup()
		return "", InitializationManifest{}, nil, emptyCleanup, errors.New("invalid scenario manifest")
	}
	nodes := scenario.TopologyLogicalNodes(filepath.Join(root, filepath.FromSlash(scenarioDoc.Source)))
	raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(scenarioDoc.Initialization)))
	if err != nil {
		cleanup()
		return "", InitializationManifest{}, nil, emptyCleanup, err
	}
	manifest, err := ParseInitializationManifest(raw, nodes)
	if err != nil {
		cleanup()
		return "", InitializationManifest{}, nil, emptyCleanup, err
	}
	return root, manifest, nodes, cleanup, nil
}

func sandboxTopology(box sandbox.Sandbox) (string, error) {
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

func quarantineWithoutInitialization(ctx context.Context, store WorkflowStore, box sandbox.Sandbox, class string) error {
	expected := box.Version()
	if err := box.Quarantine(class); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{"generation": box.Generation(), "reason": class})
	return store.UpdateSandboxWithEvent(ctx, box, expected, sandbox.EventSandboxQuarantined, payload)
}

package initialization

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pku-asal/cyberfield/internal/adapters/artifact"
	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/sandbox"
	"github.com/stretchr/testify/require"
)

type brokenArtifactStore struct{}

func (brokenArtifactStore) Put(context.Context, io.Reader) (scenario.BundleDescriptor, error) {
	return scenario.BundleDescriptor{}, errors.New("unused")
}
func (brokenArtifactStore) Open(context.Context, scenario.BundleDescriptor) (io.ReadCloser, error) {
	return nil, errors.New("corrupt artifact")
}

type scriptedAnsible struct {
	calls  int
	values [][]byte
}

type failingAnsible struct{}

func (failingAnsible) Run(context.Context, AnsibleRunRequest) (AnsibleRunResult, error) {
	return AnsibleRunResult{ExitCode: 2}, nil
}

type diagnosticAnsible struct{}

func (diagnosticAnsible) Run(context.Context, AnsibleRunRequest) (AnsibleRunResult, error) {
	return AnsibleRunResult{ExitCode: 2, Diagnostics: "fatal: guest command timed out"}, nil
}

type unavailableSecret struct{}

func (unavailableSecret) Put(context.Context, string, []byte) (string, error) {
	return "", errors.New("secret backend unavailable")
}
func (unavailableSecret) Get(context.Context, string, string) ([]byte, error) {
	return nil, errors.New("secret backend unavailable")
}
func (unavailableSecret) Delete(context.Context, string) error { return nil }

type mismatchGuest struct{}

func (mismatchGuest) Exec(context.Context, string, string, GuestExecutionRequest) (GuestExecutionResult, error) {
	return GuestExecutionResult{Status: GuestExecutionCompleted, ExitCode: 0, Stdout: []byte(strings.Repeat("0", 64))}, nil
}

type digestGuest struct{ digest string }

func (g digestGuest) Exec(context.Context, string, string, GuestExecutionRequest) (GuestExecutionResult, error) {
	return GuestExecutionResult{Status: GuestExecutionCompleted, ExitCode: 0, Stdout: []byte(g.digest)}, nil
}

type unavailableGuest struct{}

func (unavailableGuest) Exec(context.Context, string, string, GuestExecutionRequest) (GuestExecutionResult, error) {
	return GuestExecutionResult{}, errors.New("transport leaked detail")
}

func (a *scriptedAnsible) Run(_ context.Context, request AnsibleRunRequest) (AnsibleRunResult, error) {
	a.calls++
	a.values = append(a.values, append([]byte(nil), request.Values["web_proof"]...))
	if a.calls == 1 {
		return AnsibleRunResult{ExitCode: 2}, nil
	}
	return AnsibleRunResult{ExitCode: 0}, nil
}

func TestInitializerRoutesLegacyRevisionThroughVerification(t *testing.T) {
	store, _, box := provisionFixture(t)
	readyForInitialization(t, store, box)
	h := NewInitializer(store, store, nil, nil, nil, "http://sysbox", 3)
	require.NoError(t, h.Handle(context.Background(), InitializationJob{SandboxID: box.ID(), Generation: 1}))
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, sandbox.SandboxVerifying, persisted.State())
	require.Equal(t, InitializationVerifying, store.initializations[box.ID()].State)
	require.Equal(t, "verify_sandbox", store.intents[len(store.intents)-1].Type)
	require.Equal(t, 1, store.handoffCalls)
}

func TestInitializerDiscardsStaleGenerationWithoutSideEffects(t *testing.T) {
	store, _, box := provisionFixture(t)
	readyForInitialization(t, store, box)
	h := NewInitializer(store, store, nil, nil, nil, "http://sysbox", 3)
	require.ErrorIs(t, h.Handle(context.Background(), InitializationJob{SandboxID: box.ID(), Generation: 2}), ErrDiscard)
	require.Empty(t, store.initializations)
}

func TestFinalizersQuarantineWhenInitializationRecordWasNeverCreated(t *testing.T) {
	t.Run("initialize", func(t *testing.T) {
		store, _, box := provisionFixture(t)
		readyForInitialization(t, store, box)
		h := NewInitializer(store, store, nil, nil, nil, "http://sysbox", 3)
		require.NoError(t, h.FinalizeFailure(context.Background(), InitializationJob{SandboxID: box.ID(), Generation: 1}, errors.New("pre-create failure secret")))
		persisted, _ := store.GetSandbox(context.Background(), box.ID())
		require.Equal(t, sandbox.SandboxQuarantined, persisted.State())
		require.Equal(t, "initialization_exhausted", persisted.QuarantineReason())
	})
	t.Run("verify", func(t *testing.T) {
		store, _, box := provisionFixture(t)
		readyForInitialization(t, store, box)
		persisted, _ := store.GetSandbox(context.Background(), box.ID())
		require.NoError(t, persisted.MarkVerifying(1))
		store.sandboxes[box.ID()] = persisted
		h := NewInitializationVerifier(store, store, nil, nil, "http://sysbox", 3)
		require.NoError(t, h.FinalizeFailure(context.Background(), VerificationJob{SandboxID: box.ID(), Generation: 1}, errors.New("pre-create failure secret")))
		persisted, _ = store.GetSandbox(context.Background(), box.ID())
		require.Equal(t, sandbox.SandboxQuarantined, persisted.State())
		require.Equal(t, "verification_exhausted", persisted.QuarantineReason())
	})
}

func TestVerifierMakesLegacyRevisionReady(t *testing.T) {
	store, _, box := provisionFixture(t)
	readyForInitialization(t, store, box)
	initializer := NewInitializer(store, store, nil, nil, nil, "http://sysbox", 3)
	require.NoError(t, initializer.Handle(context.Background(), InitializationJob{SandboxID: box.ID(), Generation: 1}))
	verifier := NewInitializationVerifier(store, store, nil, nil, "http://sysbox", 3)
	require.NoError(t, verifier.Handle(context.Background(), VerificationJob{SandboxID: box.ID(), Generation: 1}))
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, sandbox.SandboxReady, persisted.State())
	require.Equal(t, InitializationVerified, store.initializations[box.ID()].State)
}

func TestInitializerQuarantinesCorruptBundle(t *testing.T) {
	store, legacy, box := provisionFixture(t)
	digest := strings.Repeat("a", 64)
	revision, err := scenario.NewScenarioRevisionWithBundle(legacy.ScenarioID, legacy.Provider, legacy.Source, legacy.Content(), scenario.BundleDescriptor{Digest: digest, Ref: "sha256:" + digest, Size: 10, ManifestVersion: 1})
	require.NoError(t, err)
	box, err = sandbox.NewSandbox(box.ID(), revision.ID, revision.Provider)
	require.NoError(t, err)
	store.revisions = map[string]scenario.ScenarioRevision{revision.ID: revision}
	store.sandboxes = map[string]sandbox.Sandbox{box.ID(): box}
	readyForInitialization(t, store, box)
	h := NewInitializer(store, store, brokenArtifactStore{}, nil, nil, "http://sysbox", 3)
	require.ErrorIs(t, h.Handle(context.Background(), InitializationJob{SandboxID: box.ID(), Generation: 1}), ErrDiscard)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, sandbox.SandboxQuarantined, persisted.State())
	require.NotContains(t, persisted.QuarantineReason(), "corrupt artifact")
}

func TestInitializerRetriesAnsibleWithSameGeneratedValue(t *testing.T) {
	store, artifacts, box := bundleInitializationFixture(t)
	secrets := &secretFake{values: map[string][]byte{}}
	values := NewGeneratedValueService(store, secrets)
	ansible := &scriptedAnsible{}
	h := NewInitializer(store, store, artifacts, values, ansible, "http://sysbox", 3)
	job := InitializationJob{SandboxID: box.ID(), Generation: 1}
	require.ErrorIs(t, h.Handle(context.Background(), job), ErrRetry)
	require.NoError(t, h.Handle(context.Background(), job))
	require.Equal(t, 2, ansible.calls)
	require.Equal(t, ansible.values[0], ansible.values[1])
	require.Len(t, store.generated, 1)
	initialization, err := store.GetInitialization(context.Background(), box.ID(), 1)
	require.NoError(t, err)
	require.Equal(t, 2, initialization.Attempt)
	require.Equal(t, InitializationVerifying, initialization.State)
}

func TestVerificationMismatchReturnsSameGenerationToInitialization(t *testing.T) {
	store, artifacts, box := bundleInitializationFixture(t)
	values := NewGeneratedValueService(store, &secretFake{values: map[string][]byte{}})
	ansible := &scriptedAnsible{calls: 1}
	initializer := NewInitializer(store, store, artifacts, values, ansible, "http://sysbox", 3)
	require.NoError(t, initializer.Handle(context.Background(), InitializationJob{SandboxID: box.ID(), Generation: 1}))
	verifier := NewInitializationVerifier(store, store, artifacts, NewValueVerifier(mismatchGuest{}), "http://sysbox", 3)
	require.NoError(t, verifier.Handle(context.Background(), VerificationJob{SandboxID: box.ID(), Generation: 1}))
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, sandbox.SandboxInitializing, persisted.State())
	require.Equal(t, int64(1), persisted.Generation())
	require.Equal(t, "initialize_sandbox", store.intents[len(store.intents)-1].Type)
	require.Len(t, store.generated, 1)
}

func TestVerificationTransportFailureRetriesWhileRemainingVerifying(t *testing.T) {
	store, artifacts, box := bundleInitializationFixture(t)
	values := NewGeneratedValueService(store, &secretFake{values: map[string][]byte{}})
	initializer := NewInitializer(store, store, artifacts, values, &scriptedAnsible{calls: 1}, "http://sysbox", 3)
	require.NoError(t, initializer.Handle(context.Background(), InitializationJob{SandboxID: box.ID(), Generation: 1}))
	verifier := NewInitializationVerifier(store, store, artifacts, NewValueVerifier(unavailableGuest{}), "http://sysbox", 3)
	err := verifier.Handle(context.Background(), VerificationJob{SandboxID: box.ID(), Generation: 1})
	require.ErrorIs(t, err, ErrRetry)
	require.NotContains(t, err.Error(), "leaked detail")
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, sandbox.SandboxVerifying, persisted.State())
	require.Equal(t, "verify_sandbox", store.intents[len(store.intents)-1].Type)
}

func TestInitializerRetriesTransientSecretStoreFailure(t *testing.T) {
	store, artifacts, box := bundleInitializationFixture(t)
	h := NewInitializer(store, store, artifacts, NewGeneratedValueService(store, unavailableSecret{}), failingAnsible{}, "http://sysbox", 3)
	err := h.Handle(context.Background(), InitializationJob{SandboxID: box.ID(), Generation: 1})
	require.ErrorIs(t, err, ErrRetry)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, sandbox.SandboxInitializing, persisted.State())
}

func TestInitializerQuarantinesAfterBoundedAnsibleAttempts(t *testing.T) {
	store, artifacts, box := bundleInitializationFixture(t)
	values := NewGeneratedValueService(store, &secretFake{values: map[string][]byte{}})
	h := NewInitializer(store, store, artifacts, values, failingAnsible{}, "http://sysbox", 1)
	require.ErrorIs(t, h.Handle(context.Background(), InitializationJob{SandboxID: box.ID(), Generation: 1}), ErrDiscard)
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, sandbox.SandboxQuarantined, persisted.State())
	require.Equal(t, "ansible_failed", persisted.QuarantineReason())
	require.Equal(t, 1, store.failCalls)
	initialization, err := store.GetInitialization(context.Background(), box.ID(), 1)
	require.NoError(t, err)
	require.Equal(t, InitializationFailed, initialization.State)
}

func TestInitializerReturnsSanitizedAnsibleDiagnosticsForDurableJobHistory(t *testing.T) {
	store, artifacts, box := bundleInitializationFixture(t)
	values := NewGeneratedValueService(store, &secretFake{values: map[string][]byte{}})
	h := NewInitializer(store, store, artifacts, values, diagnosticAnsible{}, "http://sysbox", 3)
	err := h.Handle(context.Background(), InitializationJob{SandboxID: box.ID(), Generation: 1})
	require.ErrorIs(t, err, ErrRetry)
	require.Contains(t, err.Error(), "fatal: guest command timed out")
}

func TestVerifierRecoversReadyTransitionAfterVerifiedPersistence(t *testing.T) {
	store, _, box := provisionFixture(t)
	readyForInitialization(t, store, box)
	initializer := NewInitializer(store, store, nil, nil, nil, "http://sysbox", 3)
	require.NoError(t, initializer.Handle(context.Background(), InitializationJob{SandboxID: box.ID(), Generation: 1}))
	initialization, err := store.GetInitialization(context.Background(), box.ID(), 1)
	require.NoError(t, err)
	expected := initialization.Version
	require.NoError(t, initialization.MarkVerified(1))
	require.NoError(t, store.UpdateInitialization(context.Background(), initialization, expected))
	verifier := NewInitializationVerifier(store, store, nil, nil, "http://sysbox", 3)
	require.NoError(t, verifier.Handle(context.Background(), VerificationJob{SandboxID: box.ID(), Generation: 1}))
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	require.Equal(t, sandbox.SandboxReady, persisted.State())
}

func TestVerifierRecoveryCompletesActiveBundleValuesBeforeReady(t *testing.T) {
	store, artifacts, box := bundleInitializationFixture(t)
	values := NewGeneratedValueService(store, &secretFake{values: map[string][]byte{}})
	initializer := NewInitializer(store, store, artifacts, values, &scriptedAnsible{calls: 1}, "http://sysbox", 3)
	require.NoError(t, initializer.Handle(context.Background(), InitializationJob{SandboxID: box.ID(), Generation: 1}))
	initialization, err := store.GetInitialization(context.Background(), box.ID(), 1)
	require.NoError(t, err)
	expected := initialization.Version
	require.NoError(t, initialization.MarkVerified(1))
	require.NoError(t, store.UpdateInitialization(context.Background(), initialization, expected))
	value, err := store.GetGeneratedValue(context.Background(), box.ID(), 1, "web_proof")
	require.NoError(t, err)
	require.Equal(t, GeneratedValueActive, value.State)
	verifier := NewInitializationVerifier(store, store, artifacts, NewValueVerifier(digestGuest{digest: value.Digest}), "http://sysbox", 3)
	require.NoError(t, verifier.Handle(context.Background(), VerificationJob{SandboxID: box.ID(), Generation: 1}))
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	value, err = store.GetGeneratedValue(context.Background(), box.ID(), 1, "web_proof")
	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxReady, persisted.State())
	require.Equal(t, GeneratedValueVerified, value.State)
}

func TestVerificationAtomicallyMarksGeneratedValuesVerifiedAndSandboxReady(t *testing.T) {
	store, artifacts, box := bundleInitializationFixture(t)
	values := NewGeneratedValueService(store, &secretFake{values: map[string][]byte{}})
	initializer := NewInitializer(store, store, artifacts, values, &scriptedAnsible{calls: 1}, "http://sysbox", 3)
	require.NoError(t, initializer.Handle(context.Background(), InitializationJob{SandboxID: box.ID(), Generation: 1}))
	value, err := store.GetGeneratedValue(context.Background(), box.ID(), 1, "web_proof")
	require.NoError(t, err)
	verifier := NewInitializationVerifier(store, store, artifacts, NewValueVerifier(digestGuest{digest: value.Digest}), "http://sysbox", 3)
	require.NoError(t, verifier.Handle(context.Background(), VerificationJob{SandboxID: box.ID(), Generation: 1}))
	persisted, _ := store.GetSandbox(context.Background(), box.ID())
	verified, err := store.GetGeneratedValue(context.Background(), box.ID(), 1, "web_proof")
	require.NoError(t, err)
	require.Equal(t, sandbox.SandboxReady, persisted.State())
	require.Equal(t, GeneratedValueVerified, verified.State)
	require.Equal(t, 1, store.completeCalls)
}

func provisionFixture(t *testing.T) (*workflowMemoryStore, scenario.ScenarioRevision, sandbox.Sandbox) {
	t.Helper()
	revision, err := scenario.NewScenarioRevision("campus", "sysbox", "topology.hcl", []byte("topology ${CYBERFIELD_INSTANCE_CIDR}"))
	require.NoError(t, err)
	box, err := sandbox.NewSandbox("box-a", revision.ID, revision.Provider)
	require.NoError(t, err)
	store := &workflowMemoryStore{memoryStore: memoryStore{
		revisions: map[string]scenario.ScenarioRevision{revision.ID: revision},
		sandboxes: map[string]sandbox.Sandbox{box.ID(): box},
	}}
	return store, revision, box
}

func bundleInitializationFixture(t *testing.T) (*workflowMemoryStore, artifact.Store, sandbox.Sandbox) {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "scenario.yaml"), []byte("name: campus\nprovider: sysbox\nsource: topology.hcl\ninitialization: initialize/manifest.yaml\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "topology.hcl"), []byte(`resource "sysbox_node" "service" {}`), 0o600))
	require.NoError(t, os.Mkdir(filepath.Join(root, "initialize"), 0o700))
	manifest := "version: 1\nadapter: ansible\nplaybook: initialize/playbook.yaml\ntimeout_seconds: 30\nvalues:\n  - key: web_proof\n    purpose: canary\n    generator: {type: random_token, bytes: 24}\n    expose_as: WEB_PROOF\nverifications:\n  - key: web_proof\n    type: command_digest\n    node: service\n    argv: [sha256sum, /proof]\n"
	require.NoError(t, os.WriteFile(filepath.Join(root, "initialize", "manifest.yaml"), []byte(manifest), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(root, "initialize", "playbook.yaml"), []byte("- hosts: service\n  tasks: []\n"), 0o600))
	raw, descriptor, err := scenario.BuildBundle(root)
	require.NoError(t, err)
	artifacts := artifact.NewLocalStore(t.TempDir())
	stored, err := artifacts.Put(context.Background(), strings.NewReader(string(raw)))
	require.NoError(t, err)
	require.Equal(t, descriptor.Digest, stored.Digest)
	revision, err := scenario.NewScenarioRevisionWithBundle("campus", "sysbox", "topology.hcl", []byte(`resource "sysbox_node" "service" {}`), descriptor)
	require.NoError(t, err)
	box, err := sandbox.NewSandbox("box-a", revision.ID, revision.Provider)
	require.NoError(t, err)
	store := &workflowMemoryStore{memoryStore: memoryStore{revisions: map[string]scenario.ScenarioRevision{revision.ID: revision}, sandboxes: map[string]sandbox.Sandbox{box.ID(): box}}, generated: map[string]GeneratedValueInstance{}}
	readyForInitialization(t, store, box)
	return store, artifacts, box
}

func readyForInitialization(t *testing.T, store *workflowMemoryStore, box sandbox.Sandbox) {
	t.Helper()
	require.NoError(t, box.MarkProvisioning())
	handle, err := sandbox.NewProviderHandle(json.RawMessage(`{"topology":"cf-box-a-g1"}`))
	require.NoError(t, err)
	require.NoError(t, box.MarkProviderRun(sandbox.ProviderOperation{ExternalID: "op", InstanceKey: "cf-box-a-g1", Status: sandbox.OperationSucceeded, Handle: handle}))
	require.NoError(t, box.MarkInitializing(sandbox.HealthObservation{Status: sandbox.HealthHealthy}, 1))
	store.sandboxes[box.ID()] = box
}

func (m *workflowMemoryStore) SaveInitialization(_ context.Context, v Initialization) error {
	if m.initializations == nil {
		m.initializations = map[string]Initialization{}
	}
	if _, ok := m.initializations[v.SandboxID]; ok {
		return sandbox.ErrAlreadyExists
	}
	m.initializations[v.SandboxID] = v
	return nil
}
func (m *workflowMemoryStore) GetInitialization(_ context.Context, sandboxID string, generation int64) (Initialization, error) {
	v, ok := m.initializations[sandboxID]
	if !ok || v.Generation != generation {
		return Initialization{}, sandbox.ErrNotFound
	}
	return v, nil
}
func (m *workflowMemoryStore) UpdateInitialization(_ context.Context, v Initialization, expected int64) error {
	current, ok := m.initializations[v.SandboxID]
	if !ok {
		return sandbox.ErrNotFound
	}
	if current.Version != expected {
		return sandbox.ErrConflict
	}
	m.initializations[v.SandboxID] = v
	return nil
}

func (m *workflowMemoryStore) EnsureGeneratedValue(_ context.Context, v GeneratedValueInstance) (GeneratedValueInstance, bool, error) {
	if existing, ok := m.generated[v.TupleKey()]; ok {
		return existing, false, nil
	}
	m.generated[v.TupleKey()] = v
	return v, true, nil
}
func (m *workflowMemoryStore) RetireGeneratedValue(context.Context, string) (GeneratedValueInstance, error) {
	return GeneratedValueInstance{}, sandbox.ErrNotFound
}
func (m *workflowMemoryStore) GetGeneratedValueByID(_ context.Context, id string) (GeneratedValueInstance, error) {
	for _, value := range m.generated {
		if value.ID == id {
			return value, nil
		}
	}
	return GeneratedValueInstance{}, sandbox.ErrNotFound
}
func (m *workflowMemoryStore) GetGeneratedValue(_ context.Context, sandboxID string, generation int64, key string) (GeneratedValueInstance, error) {
	v, ok := m.generated[fmt.Sprintf("%s/%d/%s", sandboxID, generation, key)]
	if !ok {
		return v, sandbox.ErrNotFound
	}
	return v, nil
}

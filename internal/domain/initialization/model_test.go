package initialization

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func validInitializationManifest() InitializationManifest {
	return InitializationManifest{
		Version: 1, Adapter: "ansible", Playbook: "initialize/playbook.yaml", TimeoutSeconds: 300,
		Values:        []GeneratedValueDefinition{{Key: "web_proof", Purpose: "canary", Generator: RandomTokenGenerator{Type: "random_token", Bytes: 24, Format: "flag{%s}"}, ExposeAs: "WEB_PROOF"}},
		Verifications: []VerificationDefinition{{Key: "web_proof", Type: "command_digest", Node: "service", Argv: []string{"sha256sum", "/flag"}}},
	}
}

func TestInitializationLifecycleAndRetry(t *testing.T) {
	initialization, err := NewInitialization("init-1", "box-1", 2, "rev-1", strings.Repeat("a", 64))
	require.NoError(t, err)
	require.Equal(t, InitializationPending, initialization.State)
	require.NoError(t, initialization.MarkRunning(2))
	require.Equal(t, 1, initialization.Attempt)
	require.NoError(t, initialization.MarkVerifying(2))
	require.NoError(t, initialization.MarkRunning(2))
	require.Equal(t, 2, initialization.Attempt)
	require.NoError(t, initialization.MarkVerifying(2))
	require.NoError(t, initialization.MarkVerified(2))
	require.Equal(t, InitializationVerified, initialization.State)
	require.Equal(t, int64(5), initialization.Version)
}

func TestInitializationRunningAttemptCanResumeAfterWorkerRestart(t *testing.T) {
	initialization, err := NewInitialization("init-1", "box-1", 1, "rev-1", strings.Repeat("a", 64))
	require.NoError(t, err)
	require.NoError(t, initialization.MarkRunning(1))
	require.NoError(t, initialization.MarkRunning(1))
	require.Equal(t, 2, initialization.Attempt)
	require.Equal(t, InitializationRunning, initialization.State)
}

func TestInitializationTransitionsRejectStaleGenerationAndInvalidOrder(t *testing.T) {
	initialization, err := NewInitialization("init-1", "box-1", 3, "rev-1", strings.Repeat("b", 64))
	require.NoError(t, err)
	require.ErrorIs(t, initialization.MarkRunning(2), ErrGenerationMismatch)
	require.ErrorIs(t, initialization.MarkVerifying(3), ErrInvalidInitializationTransition)
	require.NoError(t, initialization.MarkRunning(3))
	require.ErrorIs(t, initialization.MarkVerified(3), ErrInvalidInitializationTransition)
	require.NoError(t, initialization.MarkFailed(3, "ansible_exit"))
	require.Equal(t, InitializationFailed, initialization.State)
	require.Equal(t, "ansible_exit", initialization.LastErrorClass)
	require.ErrorIs(t, initialization.MarkRunning(3), ErrInvalidInitializationTransition)
}

func TestInitializationValidationConstraints(t *testing.T) {
	_, err := NewInitialization("", "box", 1, "rev", strings.Repeat("a", 64))
	require.ErrorIs(t, err, ErrInvalidInitialization)
	_, err = NewInitialization("init", "box", 1, "rev", "ABC")
	require.ErrorIs(t, err, ErrInvalidInitialization)

	now := time.Now().UTC()
	for _, value := range []Initialization{
		{ID: "init", SandboxID: "box", Generation: 1, RevisionID: "rev", BundleDigest: strings.Repeat("a", 64), State: InitializationRunning, Version: 0, Attempt: 0, CreatedAt: now, UpdatedAt: now},
		{ID: "init", SandboxID: "box", Generation: 1, RevisionID: "rev", BundleDigest: strings.Repeat("a", 64), State: InitializationPending, Version: 0, Attempt: 0, LastErrorClass: "secret", CreatedAt: now, UpdatedAt: now},
		{ID: "init", SandboxID: "box", Generation: 1, RevisionID: "rev", BundleDigest: strings.Repeat("a", 64), State: InitializationFailed, Version: 2, Attempt: 1, CreatedAt: now, UpdatedAt: now},
	} {
		require.ErrorIs(t, value.Validate(), ErrInvalidInitialization)
	}
}

func TestInitializationManifestValidation(t *testing.T) {
	require.NoError(t, validInitializationManifest().Validate([]string{"service"}))
	for _, mutate := range []func(*InitializationManifest){
		func(m *InitializationManifest) { m.Version = 2 },
		func(m *InitializationManifest) { m.Values[0].Generator.Bytes = 23 },
		func(m *InitializationManifest) { m.Values[0].Generator.Format = "%s-%s" },
		func(m *InitializationManifest) { m.Verifications = nil },
	} {
		m := validInitializationManifest()
		mutate(&m)
		require.Error(t, m.Validate([]string{"service"}))
	}
}

func TestGeneratedValueDefinitionAcceptsOpaqueAndRejectsTokenPurpose(t *testing.T) {
	definition := GeneratedValueDefinition{Key: "correlation", Purpose: "opaque", Generator: RandomTokenGenerator{Type: "random_token", Bytes: 24}, ExposeAs: "CORRELATION"}
	require.NoError(t, definition.Validate())
	definition.Purpose = "token"
	require.Error(t, definition.Validate())
}

func TestInitializationManifestRejectsUnsafeOrDuplicateFields(t *testing.T) {
	m := validInitializationManifest()
	m.Playbook = "../playbook.yaml"
	m.Values = append(m.Values, GeneratedValueDefinition{Key: "other", Purpose: "credential", Generator: RandomTokenGenerator{Type: "random_token", Bytes: 24}, ExposeAs: "WEB_PROOF"})
	require.Error(t, m.Validate([]string{"service"}))
}

func TestGeneratedValueDefinitionDigestIsStableAndSensitive(t *testing.T) {
	a := validInitializationManifest().Values[0]
	first, err := a.Digest()
	require.NoError(t, err)
	second, err := a.Digest()
	require.NoError(t, err)
	require.Equal(t, first, second)
	a.Generator.Bytes++
	changed, err := a.Digest()
	require.NoError(t, err)
	require.NotEqual(t, first, changed)
}

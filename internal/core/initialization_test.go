package core

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func validInitializationManifest() InitializationManifest {
	return InitializationManifest{
		Version: 1, Adapter: "ansible", Playbook: "initialize/playbook.yaml", TimeoutSeconds: 300,
		Values:        []GeneratedValueDefinition{{Key: "web_proof", Purpose: "canary", Generator: RandomTokenGenerator{Type: "random_token", Bytes: 24, Format: "flag{%s}"}, ExposeAs: "WEB_PROOF"}},
		Verifications: []VerificationDefinition{{Key: "web_proof", Type: "command_digest", Node: "service", Argv: []string{"sha256sum", "/flag"}}},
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

package scenario

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNewScenarioRevisionComputesDigestAndID(t *testing.T) {
	content := []byte("resource \"sysbox_network\" \"lab\" {}")
	wantDigestBytes := sha256.Sum256(content)
	wantDigest := hex.EncodeToString(wantDigestBytes[:])

	revision, err := NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", content)

	require.NoError(t, err)
	require.Equal(t, wantDigest, revision.Digest)
	require.Equal(t, "campus-easy-"+wantDigest[:12], revision.ID)
	require.Equal(t, "campus-easy", revision.ScenarioID)
	require.Equal(t, "sysbox", revision.Provider)
	require.Equal(t, "topology.hcl", revision.Source)
	require.False(t, revision.CreatedAt.IsZero())
}

func TestNewScenarioRevisionCopiesContent(t *testing.T) {
	content := []byte("resource \"sysbox_network\" \"lab\" {}")
	revision, err := NewScenarioRevision("campus-easy", "sysbox", "topology.hcl", content)
	require.NoError(t, err)

	content[0] = 'X'

	require.NotEqual(t, content, revision.Content())
	require.Equal(t, []byte("resource \"sysbox_network\" \"lab\" {}"), revision.Content())

	returned := revision.Content()
	returned[0] = 'Y'
	require.Equal(t, []byte("resource \"sysbox_network\" \"lab\" {}"), revision.Content())
}

func TestNewScenarioRevisionRejectsMissingFields(t *testing.T) {
	tests := []struct {
		name       string
		scenarioID string
		provider   string
		source     string
		content    []byte
	}{
		{name: "scenario ID", provider: "sysbox", source: "topology.hcl", content: []byte("topology")},
		{name: "provider", scenarioID: "campus-easy", source: "topology.hcl", content: []byte("topology")},
		{name: "source", scenarioID: "campus-easy", provider: "sysbox", content: []byte("topology")},
		{name: "content", scenarioID: "campus-easy", provider: "sysbox", source: "topology.hcl"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewScenarioRevision(tt.scenarioID, tt.provider, tt.source, tt.content)
			require.Error(t, err)
		})
	}
}

func TestRehydrateScenarioRevisionPreservesPersistedData(t *testing.T) {
	createdAt := time.Date(2026, time.August, 13, 9, 30, 0, 0, time.UTC)
	content := []byte("persisted topology")
	digestBytes := sha256.Sum256(content)
	digest := hex.EncodeToString(digestBytes[:])
	revision, err := RehydrateScenarioRevision(ScenarioRevisionSnapshot{
		ID: "campus-easy-" + digest[:12], ScenarioID: "campus-easy", Provider: "sysbox",
		Source: "topology.hcl", Digest: digest, Content: content, CreatedAt: createdAt,
	})
	require.NoError(t, err)
	content[0] = 'X'
	require.Equal(t, createdAt, revision.CreatedAt)
	require.Equal(t, []byte("persisted topology"), revision.Content())
}

func TestRehydrateScenarioRevisionRejectsDigestMismatch(t *testing.T) {
	_, err := RehydrateScenarioRevision(ScenarioRevisionSnapshot{
		ID: "campus-easy-0123456789ab", ScenarioID: "campus-easy", Provider: "sysbox",
		Source: "topology.hcl", Digest: "0123456789abcdef", Content: []byte("persisted topology"), CreatedAt: time.Now().UTC(),
	})
	require.ErrorIs(t, err, ErrInvalidScenarioRevision)
}

func TestScenarioRevisionRoundTripsOptionalBundle(t *testing.T) {
	content := []byte("topology")
	sum := sha256.Sum256(content)
	_ = hex.EncodeToString(sum[:])
	bundle := BundleDescriptor{Digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Ref: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Size: 42, ManifestVersion: 1}
	revision, err := RehydrateScenarioRevision(ScenarioRevisionSnapshot{ID: "campus-" + bundle.Digest[:12], ScenarioID: "campus", Provider: "sysbox", Source: "topology.hcl", Digest: bundle.Digest, Content: content, Bundle: &bundle, CreatedAt: time.Now().UTC()})
	require.NoError(t, err)
	require.Equal(t, bundle, *revision.Bundle)
	bundle.Ref = "changed"
	require.NotEqual(t, bundle.Ref, revision.Snapshot().Bundle.Ref)
}

func TestNewScenarioRevisionWithBundleKeepsLegacyTopologyContent(t *testing.T) {
	content := []byte("topology")
	bundle := BundleDescriptor{Digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Ref: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Size: 42, ManifestVersion: 1}
	revision, err := NewScenarioRevisionWithBundle("campus", "sysbox", "topology.hcl", content, bundle)
	require.NoError(t, err)
	legacy, err := NewScenarioRevision("campus", "sysbox", "topology.hcl", content)
	require.NoError(t, err)
	require.NotEqual(t, legacy.ID, revision.ID)
	require.Equal(t, legacy.Content(), revision.Content())
	require.Equal(t, bundle, *revision.Bundle)
}

func TestBundleRevisionIdentityUsesBundleDigest(t *testing.T) {
	content := []byte("same topology")
	a := BundleDescriptor{Digest: strings.Repeat("a", 64), Ref: "sha256:" + strings.Repeat("a", 64), Size: 42, ManifestVersion: 1}
	b := BundleDescriptor{Digest: strings.Repeat("b", 64), Ref: "sha256:" + strings.Repeat("b", 64), Size: 43, ManifestVersion: 1}
	first, err := NewScenarioRevisionWithBundle("campus", "sysbox", "topology.hcl", content, a)
	require.NoError(t, err)
	second, err := NewScenarioRevisionWithBundle("campus", "sysbox", "topology.hcl", content, b)
	require.NoError(t, err)
	require.NotEqual(t, first.ID, second.ID)
	require.Equal(t, a.Digest, first.Digest)
}

func TestBundleDescriptorRequiresCanonicalSHA256AndVersionOne(t *testing.T) {
	content := []byte("topology")
	for _, bundle := range []BundleDescriptor{{Digest: "abc", Ref: "sha256:abc", Size: 1, ManifestVersion: 1}, {Digest: strings.Repeat("A", 64), Ref: "sha256:" + strings.Repeat("A", 64), Size: 1, ManifestVersion: 1}, {Digest: strings.Repeat("a", 64), Ref: "other", Size: 1, ManifestVersion: 1}, {Digest: strings.Repeat("a", 64), Ref: "sha256:" + strings.Repeat("a", 64), Size: 1, ManifestVersion: 2}} {
		_, err := NewScenarioRevisionWithBundle("campus", "sysbox", "topology.hcl", content, bundle)
		require.ErrorIs(t, err, ErrInvalidScenarioRevision)
	}
}

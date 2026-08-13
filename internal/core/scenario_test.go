package core

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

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

package campaign_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/pku-asal/cyberfield/internal/core/campaign"
)

func TestDeriveTopologyNameIsDeterministic(t *testing.T) {
	first, err := campaign.DeriveTopologyName("spring25", "team-a", "sha256:abc123", 0)
	require.NoError(t, err)
	second, err := campaign.DeriveTopologyName("spring25", "team-a", "sha256:abc123", 0)
	require.NoError(t, err)

	require.Equal(t, first, second)
	require.True(t, strings.HasPrefix(first, campaign.TopologyNamePrefix),
		"managed topologies must carry the prefix so orphan detection can find them")
}

func TestDeriveTopologyNameSeparatesTeamsScenariosAndGenerations(t *testing.T) {
	base, err := campaign.DeriveTopologyName("spring25", "team-a", "sha256:abc123", 0)
	require.NoError(t, err)

	otherTeam, err := campaign.DeriveTopologyName("spring25", "team-b", "sha256:abc123", 0)
	require.NoError(t, err)
	require.NotEqual(t, base, otherTeam)

	otherScenario, err := campaign.DeriveTopologyName("spring25", "team-a", "sha256:def456", 0)
	require.NoError(t, err)
	require.NotEqual(t, base, otherScenario)

	// A rebuild must not reuse the name: the previous generation may still be
	// destroying, and it may need to be kept for forensics.
	nextGeneration, err := campaign.DeriveTopologyName("spring25", "team-a", "sha256:abc123", 1)
	require.NoError(t, err)
	require.NotEqual(t, base, nextGeneration)
}

func TestDeriveTopologyNameRejectsUnusableIdentifiers(t *testing.T) {
	for name, testCase := range map[string]struct {
		campaignID, teamID, revisionID string
		generation                     int
	}{
		"empty campaign":      {"", "team-a", "sha256:abc", 0},
		"empty team":          {"spring25", "", "sha256:abc", 0},
		"empty revision":      {"spring25", "team-a", "", 0},
		"uppercase team":      {"spring25", "Team-A", "sha256:abc", 0},
		"underscore team":     {"spring25", "team_a", "sha256:abc", 0},
		"leading dash team":   {"spring25", "-team", "sha256:abc", 0},
		"negative generation": {"spring25", "team-a", "sha256:abc", -1},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := campaign.DeriveTopologyName(testCase.campaignID, testCase.teamID, testCase.revisionID, testCase.generation)
			require.ErrorIs(t, err, campaign.ErrInvalidAssignment)
		})
	}
}

func TestAssignmentIsTerminalOnlyWithAnOutcome(t *testing.T) {
	pending := campaign.Assignment{}
	require.False(t, pending.IsTerminal())

	ready := campaign.OutcomeReady
	settled := campaign.Assignment{Outcome: &ready}
	require.True(t, settled.IsTerminal())
}

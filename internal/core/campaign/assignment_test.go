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

func TestDeriveAssignmentIDIsDeterministicAndDistinct(t *testing.T) {
	base := campaign.DeriveAssignmentID("spring25", "team-a", "sha256:abc")
	require.Equal(t, base, campaign.DeriveAssignmentID("spring25", "team-a", "sha256:abc"),
		"same triple must yield the same id — this is what makes commit idempotent")

	require.NotEqual(t, base, campaign.DeriveAssignmentID("spring25", "team-b", "sha256:abc"),
		"different team must yield a different id")
	require.NotEqual(t, base, campaign.DeriveAssignmentID("spring25", "team-a", "sha256:def"),
		"different scenario revision must yield a different id")
	require.NotEqual(t, base, campaign.DeriveAssignmentID("fall25", "team-a", "sha256:abc"),
		"different campaign must yield a different id")
}

func TestDeriveSubnetPrefixIsDeterministicAndInRange(t *testing.T) {
	prefix := campaign.DeriveSubnetPrefix("assign-1")
	require.Equal(t, prefix, campaign.DeriveSubnetPrefix("assign-1"),
		"same assignment must yield the same subnet — re-applies must not drift")

	parts := strings.Split(prefix, ".")
	require.Len(t, parts, 3, "prefix must be a /24 third octet like 10.200.N")
	require.Equal(t, "10", parts[0])
	require.Equal(t, "200", parts[1])
	require.NotEqual(t, "0", parts[2], "third octet must stay in 1..254")
	require.NotEqual(t, "255", parts[2], "third octet must stay in 1..254")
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

package campaign_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

func TestValidateIdentifier(t *testing.T) {
	for _, value := range []string{"test-2026", "a", "team-0123", "cf-01j8k7m2e9f3a1b6"} {
		require.NoError(t, campaign.ValidateIdentifier(value))
	}
	for _, value := range []string{"", "测试", "Test", "team_id", "-leading", "trailing-", "a/route"} {
		require.Error(t, campaign.ValidateIdentifier(value), value)
	}
}

func TestNewCampaignIDIsResourceSafe(t *testing.T) {
	id, err := campaign.NewCampaignID()
	require.NoError(t, err)
	require.Regexp(t, regexp.MustCompile(`^cf-[a-f0-9]{16}$`), id)
}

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

func TestAdversarialMatchIDSeparatesBluePairings(t *testing.T) {
	first := campaign.DeriveAdversarialMatchID("spring25", "red-a", "blue-a")
	require.Equal(t, first, campaign.DeriveAdversarialMatchID("spring25", "red-a", "blue-a"))
	require.NotEqual(t, first, campaign.DeriveAdversarialMatchID("spring25", "red-a", "blue-b"))
	require.NotEqual(t, first, campaign.DeriveOffensiveMatchID("spring25", "red-a"))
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

func TestShortRevisionIDIsEightHexAndEmbeddedInTopologyName(t *testing.T) {
	short := campaign.ShortRevisionID("sha256:abc123")
	require.Len(t, short, 8, "short must be 8 hex chars to fit a resource-name segment")
	require.Equal(t, short, campaign.ShortRevisionID("sha256:abc123"),
		"short must be deterministic — the reverse-look-up depends on it")

	name, err := campaign.DeriveTopologyName("spring25", "team-a", "sha256:abc123", 0)
	require.NoError(t, err)
	require.Contains(t, name, "-"+short+"-g0",
		"topology name must embed ShortRevisionID so the SLA collector can extract it")
}

func TestAssignmentIsTerminalOnlyWithAnOutcome(t *testing.T) {
	pending := campaign.Assignment{}
	require.False(t, pending.IsTerminal())

	ready := campaign.OutcomeReady
	settled := campaign.Assignment{Outcome: &ready}
	require.True(t, settled.IsTerminal())
}

func TestAssignmentRuntimeGuards(t *testing.T) {
	ready := campaign.OutcomeReady
	a := campaign.Assignment{Active: true, Generation: 2}
	require.True(t, a.CanExecuteGeneration(2))
	require.False(t, a.CanExecuteGeneration(1))
	a.Outcome = &ready
	require.False(t, a.CanExecuteGeneration(2), "terminal assignments cannot start another runtime generation")
	require.True(t, a.ReadyForAccess())
	a.Active = false
	require.False(t, a.ReadyForAccess())
}

func TestImportedIncarnationsHaveDistinctRuntimeNames(t *testing.T) {
	a := campaign.Assignment{ID: "a1", CampaignID: "campaign", TeamID: "red", ScenarioRevisionID: "rev", Active: true}
	first, err := a.TopologyForGeneration(0)
	require.NoError(t, err)
	a.RuntimeIdentity = "rev:a2"
	second, err := a.TopologyForGeneration(0)
	require.NoError(t, err)
	require.NotEqual(t, first, second)
	a.Retired = true
	require.False(t, a.ReadyForAccess())
	require.False(t, a.CanExecuteGeneration(0))
}

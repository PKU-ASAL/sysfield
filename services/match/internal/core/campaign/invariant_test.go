package campaign_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
)

func TestOrphanTopologiesSubtractsTheExpectedSet(t *testing.T) {
	expected := []campaign.Assignment{
		{TopologyName: "cf-spring25-team-a-6ca13d52-g0"},
		{TopologyName: "cf-spring25-team-b-6ca13d52-g1"},
	}
	managed := []string{
		"cf-spring25-team-a-6ca13d52-g0",
		"cf-spring25-team-b-6ca13d52-g0", // superseded generation, still around
		"cf-spring25-team-b-6ca13d52-g1",
		"cf-spring25-team-c-6ca13d52-g0", // no assignment claims it
	}

	orphans := campaign.OrphanTopologies(managed, expected)

	require.Equal(t, []string{
		"cf-spring25-team-b-6ca13d52-g0",
		"cf-spring25-team-c-6ca13d52-g0",
	}, orphans)
}

func TestOrphanTopologiesIgnoresUnmanagedNames(t *testing.T) {
	// A topology without the prefix belongs to someone else — a developer
	// running sysbox by hand, another tool. Reporting it as our orphan would
	// invite deleting other people's work.
	orphans := campaign.OrphanTopologies(
		[]string{"my-debug-lab", "cf-spring25-team-a-6ca13d52-g0"},
		nil,
	)
	require.Equal(t, []string{"cf-spring25-team-a-6ca13d52-g0"}, orphans)
}

func TestOrphanTopologiesReturnsEmptyNotNilWhenNothingIsOrphaned(t *testing.T) {
	orphans := campaign.OrphanTopologies(nil, nil)
	require.Empty(t, orphans)
}

func TestValidateDeadlineLayeringRequiresTheInnermostToExpireFirst(t *testing.T) {
	// The lesson behind this test: a check declaring a 10s timeout once ran for
	// 133.5s because the outer client budget expired first, and the error the
	// operator got was "polling limit reached" — carrying no information about
	// what actually failed.
	require.NoError(t, campaign.ValidateDeadlineLayering(
		10*time.Second,
		12*time.Second,
		30*time.Minute,
	))

	for name, testCase := range map[string]struct {
		check, topology, assignment time.Duration
	}{
		"topology not longer than check":   {10 * time.Second, 10 * time.Second, 30 * time.Minute},
		"assignment shorter than topology": {10 * time.Second, 12 * time.Second, 11 * time.Second},
		"check budget is zero":             {0, 12 * time.Second, 30 * time.Minute},
		"assignment budget is negative":    {10 * time.Second, 12 * time.Second, -time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			err := campaign.ValidateDeadlineLayering(testCase.check, testCase.topology, testCase.assignment)
			require.ErrorIs(t, err, campaign.ErrDeadlineLayering)
		})
	}
}

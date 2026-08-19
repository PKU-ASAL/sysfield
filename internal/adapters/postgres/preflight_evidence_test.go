package postgres

import (
	"context"
	"testing"

	"github.com/pku-asal/cyberfield/internal/catalog"
	"github.com/pku-asal/cyberfield/internal/competition"
	"github.com/stretchr/testify/require"
)

type preflightCatalogFake struct {
	teams      []competition.Team
	challenges []competition.Challenge
	revisions  map[string]catalog.ScenarioRevision
}

func (f *preflightCatalogFake) ListCompetitionTeams(context.Context, string) ([]competition.Team, error) {
	return f.teams, nil
}
func (f *preflightCatalogFake) ListCompetitionChallenges(context.Context, string) ([]competition.Challenge, error) {
	return f.challenges, nil
}
func (f *preflightCatalogFake) GetRevision(_ context.Context, id string) (catalog.ScenarioRevision, error) {
	return f.revisions[id], nil
}

type preflightRevisionFake struct{}

func (preflightRevisionFake) IsCompetitionEligibleRevision(context.Context, string) (bool, error) {
	return true, nil
}

func TestPreflightEvidenceProviderCollectsCatalogAndFailsClosedForInfrastructure(t *testing.T) {
	revision, err := catalog.NewScenarioRevision("scenario", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	fake := &preflightCatalogFake{
		teams:      []competition.Team{{ID: "team-a"}, {ID: "team-b"}},
		challenges: []competition.Challenge{{ID: "challenge-a", RevisionID: "revision-a"}},
		revisions:  map[string]catalog.ScenarioRevision{"revision-a": revision},
	}
	input, err := (&PreflightEvidenceProvider{Store: fake, Revisions: preflightRevisionFake{}}).CollectPreflightEvidence(context.Background(), "competition-a", 2)
	require.NoError(t, err)
	require.Equal(t, 2, input.Teams)
	require.Len(t, input.Challenges, 1)
	require.True(t, input.Challenges[0].Validated)
	require.False(t, input.Challenges[0].PlanValid)
	require.False(t, input.Agent.Online)
	require.False(t, input.Network.ReservedConfigured)
}

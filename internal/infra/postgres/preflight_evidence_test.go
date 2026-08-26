package postgres

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/pku-asal/cyberfield/internal/domain/scenario"
	"github.com/pku-asal/cyberfield/internal/domain/competition"
	"github.com/stretchr/testify/require"
)

type preflightCatalogFake struct {
	teams      []competition.Team
	challenges []competition.Challenge
	revisions  map[string]scenario.ScenarioRevision
	evidence   map[string]InfrastructureEvidence
}

func (f *preflightCatalogFake) ListCompetitionTeams(context.Context, string) ([]competition.Team, error) {
	return f.teams, nil
}
func (f *preflightCatalogFake) ListCompetitionChallenges(context.Context, string) ([]competition.Challenge, error) {
	return f.challenges, nil
}
func (f *preflightCatalogFake) GetRevision(_ context.Context, id string) (scenario.ScenarioRevision, error) {
	return f.revisions[id], nil
}
func (f *preflightCatalogFake) GetInfrastructureEvidence(_ context.Context, revisionID, digest string, now time.Time) (InfrastructureEvidence, error) {
	evidence, ok := f.evidence[revisionID]
	if !ok || evidence.RevisionDigest != digest || !evidence.ExpiresAt.After(now) {
		return InfrastructureEvidence{}, ErrInfrastructureEvidenceUnavailable
	}
	return evidence, nil
}
func (f *preflightCatalogFake) PreflightNetworkCapacity(context.Context, netip.Prefix) (competition.NetworkPreflight, error) {
	return competition.NetworkPreflight{SandboxCIDRs: 4, RunnerClientAddrs: 4, ReservedConfigured: true}, nil
}

type preflightRevisionFake struct{}

func (preflightRevisionFake) IsCompetitionEligibleRevision(context.Context, string) (bool, error) {
	return true, nil
}

func TestPreflightEvidenceProviderCollectsCatalogAndFailsClosedForInfrastructure(t *testing.T) {
	revision, err := scenario.NewScenarioRevision("scenario", "sysbox", "topology.hcl", []byte("topology"))
	require.NoError(t, err)
	fake := &preflightCatalogFake{
		teams:      []competition.Team{{ID: "team-a"}, {ID: "team-b"}},
		challenges: []competition.Challenge{{ID: "challenge-a", RevisionID: "revision-a"}},
		revisions:  map[string]scenario.ScenarioRevision{"revision-a": revision},
	}
	input, err := (&PreflightEvidenceProvider{Store: fake, Revisions: preflightRevisionFake{}, RunnerClientPool: netip.MustParsePrefix("10.250.0.0/24")}).CollectPreflightEvidence(context.Background(), "competition-a", 2)
	require.NoError(t, err)
	require.Equal(t, 2, input.Teams)
	require.Len(t, input.Challenges, 1)
	require.True(t, input.Challenges[0].Validated)
	require.False(t, input.Challenges[0].PlanValid)
	require.False(t, input.Agent.Online)
	require.True(t, input.Network.ReservedConfigured, "network evidence is independent from missing provider evidence")
}

func TestPreflightEvidenceProviderCombinesFreshDigestBoundSnapshots(t *testing.T) {
	now := time.Date(2026, 8, 20, 2, 0, 0, 0, time.UTC)
	fake := &preflightCatalogFake{revisions: map[string]scenario.ScenarioRevision{}, evidence: map[string]InfrastructureEvidence{}}
	for _, id := range []string{"revision-a", "revision-b"} {
		revision, err := scenario.NewScenarioRevision(id, "sysbox", "topology.hcl", []byte("topology-"+id))
		require.NoError(t, err)
		fake.revisions[id] = revision
		fake.challenges = append(fake.challenges, competition.Challenge{ID: "challenge-" + id, RevisionID: id})
		fake.evidence[id] = InfrastructureEvidence{
			RevisionID: id, RevisionDigest: revision.Digest, AgentID: "host-a", Decision: "ready", PlanValid: true, PlanApplicable: true, EnvelopeComplete: true,
			Capabilities: []string{"docker", "firecracker", "libvirt", "network", "tap", "veth", "guest-exec", "guest-files"},
			RequiredCPU:  4, AvailableCPU: 64, RequiredMemory: 1 << 30, AvailableMemory: 64 << 30,
			RequiredDisk: 1 << 30, AvailableDisk: 1 << 40, RequiredArtifact: 1, AvailableArtifact: 3,
			GuestExecAt: now.Add(-time.Minute), GuestFileAt: now.Add(-time.Minute), ObservedAt: now, ExpiresAt: now.Add(time.Minute),
		}
	}
	fake.teams = []competition.Team{{ID: "team-a"}, {ID: "team-b"}}
	provider := &PreflightEvidenceProvider{Store: fake, Revisions: preflightRevisionFake{}, RunnerClientPool: netip.MustParsePrefix("10.250.0.0/24"), Now: func() time.Time { return now }}

	input, err := provider.CollectPreflightEvidence(context.Background(), "competition-a", 2)

	require.NoError(t, err)
	require.True(t, input.Agent.Online)
	require.True(t, input.Agent.CanOwnAll)
	require.Equal(t, int64(16), input.Resources.RequiredCPU, "two teams multiply each challenge envelope")
	require.Equal(t, int64(64), input.Resources.AvailableCPU, "host capacity is counted once")
	require.Equal(t, int64(2), input.Resources.RequiredArtifact, "immutable artifacts are shared across teams")
	require.Equal(t, now.Add(-time.Minute), input.Evidence.GuestExecAt)
	for _, challenge := range input.Challenges {
		require.True(t, challenge.PlanValid)
		require.True(t, challenge.ReservedNetworks)
	}
}

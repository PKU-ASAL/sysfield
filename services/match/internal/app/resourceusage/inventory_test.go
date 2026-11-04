package resourceusage

import (
	"context"
	"errors"
	"git.pku.edu.cn/oslab/sysfield/services/match/internal/core/campaign"
	"github.com/stretchr/testify/require"
	"testing"
)

type inventoryFunc func(context.Context, string) ([]Resource, error)

func (f inventoryFunc) Resources(ctx context.Context, name string) ([]Resource, error) {
	return f(ctx, name)
}
func TestDiscoverUsesAuthoritativeOwnershipAndGeneration(t *testing.T) {
	for _, team := range []string{"team-a-1", "team-a-2"} {
		a := campaign.Assignment{ID: "assignment-" + team, CampaignID: "spring-competition", TeamID: team, ScenarioRevisionID: "sha256:revision", Generation: 3}
		expected, err := campaign.DeriveTopologyName(a.CampaignID, a.TeamID, a.ScenarioRevisionID, a.Generation)
		require.NoError(t, err)
		source := inventoryFunc(func(_ context.Context, topology string) ([]Resource, error) {
			require.Equal(t, expected, topology)
			return []Resource{{Resource: "node.web", Type: "node", Provider: "docker", ExternalID: "container-" + team}, {Resource: "node.vm", Type: "node", Provider: "libvirt", ExternalID: "domain-" + team}, {Resource: "network.lan", Type: "network", Provider: "docker", ExternalID: "network"}, {Resource: "node.pending", Type: "node", Provider: "docker"}}, nil
		})
		owners, err := Discover(t.Context(), source, "host-01", a)
		require.NoError(t, err)
		require.Len(t, owners, 2)
		for _, owner := range owners {
			require.Equal(t, a.ID, owner.AssignmentID)
			require.Equal(t, team, owner.TeamID)
			require.Equal(t, 3, owner.Generation)
			require.Equal(t, "host-01", owner.HostID)
			require.Equal(t, expected, owner.Topology)
		}
	}
}
func TestDiscoverPreservesInventoryFailure(t *testing.T) {
	failure := errors.New("inventory unavailable")
	source := inventoryFunc(func(context.Context, string) ([]Resource, error) { return nil, failure })
	_, err := Discover(t.Context(), source, "host", campaign.Assignment{ID: "a", CampaignID: "c", TeamID: "t", ScenarioRevisionID: "r"})
	require.ErrorIs(t, err, failure)
}
func TestDiscoverRequiresExplicitHost(t *testing.T) {
	_, err := Discover(t.Context(), nil, "", campaign.Assignment{})
	require.Error(t, err)
}
